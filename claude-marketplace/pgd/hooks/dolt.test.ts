// Tests of the dolt probe: gating on components.beads, the 30 second interval, the classification of
// each run, the consecutive-refused and timeout-window rules, and the shared store.
import { expect, test } from 'claude-code/testing'
import { ALERT_ITEMS } from './alerts'
import { registerComponents } from './components'
import {
  classifyDolt,
  doltState,
  DOLT_INTERVAL_MS,
  pushSample,
  setDoltClock,
  type DoltSample,
} from './dolt'
import { resetMetrics, snapshot } from './metrics'
import { setOptions } from './options'
import { initSources, readCached } from './source'
import { fakeClock, stubHost } from './testkit'
import { DEFAULT_OPTIONS, type PgdOptions } from './types'

const withBeads = (beads: boolean): PgdOptions => ({
  ...DEFAULT_OPTIONS,
  components: { ...DEFAULT_OPTIONS.components, beads, assume: false, sessionMode: false, sessionName: false },
})

// The real `bd dolt test` outputs, as observed: ok, a refused connection, no workspace, a bad -C.
const OK = { exitCode: 0, stdout: 'Testing connection to 127.0.0.1:25252...\n✓ Connection successful\n' }
const REFUSED = {
  exitCode: 1,
  stdout: 'Testing connection to 127.0.0.1:1...\n✗ Connection failed\nStart the server with: bd dolt start\n',
}
const NO_WORKSPACE = {
  exitCode: 1,
  stderr: "Error: no active beads workspace found\nHint: run 'bd where' to inspect the resolved workspace\n",
}
const NO_PROJECT = { exitCode: 1, stderr: 'Error: cannot use -C directory /x: no beads project found\n' }
const EMBEDDED = { exitCode: 1, stderr: 'Error: not supported in embedded mode (no Dolt server)\n' }
const TIMEOUT = new Error('process timed out after 5000ms')

type Step = { exitCode: number; stdout?: string; stderr?: string } | Error

// Each probe consumes the next step; the last one repeats.
function boot(options: PgdOptions, steps: Step[] = [OK]) {
  const clock = fakeClock()
  const s = stubHost()
  let i = 0
  s.host.process.run = async (argv: string[], init: unknown) => {
    s.calls.push('process.run')
    s.calls.push(`argv ${argv.join(' ')} ${JSON.stringify(init)}`)
    const step = steps[Math.min(i++, steps.length - 1)]
    if (step instanceof Error) throw step
    return step
  }
  resetMetrics()
  setDoltClock(clock.now)
  setOptions(options)
  initSources(s.host, { now: clock.now, setTimer: clock.setTimer })
  registerComponents(options, s.host)
  return { clock, s }
}

const runs = (calls: string[]) => calls.filter(c => c === 'process.run').length
const tick = async (clock: ReturnType<typeof fakeClock>, n: number) => {
  for (let k = 0; k < n; k++) await clock.advance(DOLT_INTERVAL_MS)
}
const errorCount = (kind: string) =>
  snapshot()
    .filter(x => x.name === 'pgd_fetch_errors_total' && x.labels.source === 'dolt' && x.labels.kind === kind)
    .reduce((n, x) => n + x.value, 0)

test('with beads off there is no probe, no timer and no dolt value', async () => {
  const { clock, s } = boot(withBeads(false))
  await clock.advance(120_000)
  expect(runs(s.calls)).toBe(0)
  expect(clock.pending()).toBe(0)
  expect(readCached('dolt')).toBe(undefined)
})

test('with beads on the probe runs at start and at most every 30 seconds', async () => {
  const { clock, s } = boot(withBeads(true))
  await clock.advance(1)
  expect(runs(s.calls)).toBe(1)
  expect(readCached('dolt')).toBe('ok')
  await clock.advance(DOLT_INTERVAL_MS - 2)
  expect(runs(s.calls)).toBe(1)
  await clock.advance(2)
  expect(runs(s.calls)).toBe(2)
  await clock.advance(DOLT_INTERVAL_MS)
  expect(runs(s.calls)).toBe(3)
})

test('the probe names the session directory with -C and passes a timeout', async () => {
  const { clock, s } = boot(withBeads(true))
  await clock.advance(1)
  expect(s.calls.some(c => c.startsWith('argv bd -C /work/repo dolt test') && c.includes('timeoutMs'))).toBe(true)
})

test('each real bd output is classified by exit code and text', () => {
  expect(classifyDolt(OK, false)).toBe('ok')
  expect(classifyDolt(REFUSED, false)).toBe('refused')
  expect(classifyDolt(NO_WORKSPACE, false)).toBe('none')
  expect(classifyDolt(NO_PROJECT, false)).toBe('none')
  expect(classifyDolt(EMBEDDED, false)).toBe('none')
  expect(classifyDolt(TIMEOUT, true)).toBe('timeout')
  // anything unrecognised is unknown, never refused, so a reworded bd message cannot alert
  expect(classifyDolt({ exitCode: 2, stderr: 'something new' }, false)).toBe('unknown')
  expect(classifyDolt({ exitCode: 1, stderr: 'Error: reworded' }, false)).toBe('unknown')
  expect(classifyDolt({}, false)).toBe('unknown')
  expect(classifyDolt(new Error('spawn bd ENOENT'), true)).toBe('unknown')
})

test('one refused run raises no alert, two in a row make dolt unavailable, a success clears it', async () => {
  const { clock } = boot(withBeads(true), [OK, REFUSED, REFUSED, OK])
  await clock.advance(1)
  expect(readCached('dolt')).toBe('ok')
  await tick(clock, 1)
  expect(readCached('dolt')).toBe('ok') // one refused
  await tick(clock, 1)
  expect(readCached('dolt')).toBe('unavailable')
  await tick(clock, 1)
  expect(readCached('dolt')).toBe('ok')
})

test('sampling stays at 30 seconds while the server refuses (no backoff)', async () => {
  const { clock, s } = boot(withBeads(true), [REFUSED])
  await clock.advance(1)
  await tick(clock, 4)
  expect(runs(s.calls)).toBe(5)
  expect(errorCount('refused')).toBe(5)
})

test('no beads workspace is silent: no alert, no sample, nothing counted', async () => {
  const { clock } = boot(withBeads(true), [REFUSED, NO_WORKSPACE, REFUSED])
  await clock.advance(1)
  await tick(clock, 1)
  expect(readCached('dolt')).toBe('none')
  expect(errorCount('refused')).toBe(1)
  await tick(clock, 1)
  // the no-workspace run cleared the history, so one refused run is not yet an alert
  expect(readCached('dolt')).toBe('ok')
})

test('an unknown run is logged and counted but never a sample', async () => {
  const bad = { exitCode: 2, stderr: 'something new' }
  const { clock } = boot(withBeads(true), [REFUSED, bad, REFUSED])
  await clock.advance(1)
  await tick(clock, 2)
  expect(errorCount('unknown')).toBe(1)
  // refused, unknown, refused: the unknown run is no sample, so the two refused runs are consecutive
  expect(readCached('dolt')).toBe('unavailable')
})

test('timeouts: one or two raise nothing, three of the last six make dolt slow', async () => {
  const { clock } = boot(withBeads(true), [OK, TIMEOUT, OK, TIMEOUT, OK, TIMEOUT, OK])
  await clock.advance(1)
  await tick(clock, 1)
  expect(readCached('dolt')).toBe('ok')
  await tick(clock, 2)
  expect(readCached('dolt')).toBe('ok') // two timeouts
  await tick(clock, 2)
  expect(readCached('dolt')).toBe('slow') // three timeouts in the last six samples
  expect(errorCount('timeout')).toBe(3)
  await tick(clock, 1)
  expect(readCached('dolt')).toBe('slow') // the last six are timeout, ok, timeout, ok, timeout, ok: still three
})

test('the window rolls: slow clears once timeouts leave the last six samples', async () => {
  const { clock } = boot(withBeads(true), [TIMEOUT, TIMEOUT, TIMEOUT, OK])
  await clock.advance(1)
  await tick(clock, 2)
  expect(readCached('dolt')).toBe('slow')
  await tick(clock, 5) // three more ok runs push the timeouts out
  expect(readCached('dolt')).toBe('ok')
})

test('doltState: unavailable beats slow, an empty window is ok', () => {
  const s = (kind: DoltSample['kind'], t = 0): DoltSample => ({ t, kind })
  expect(doltState([])).toBe('ok')
  expect(doltState([s('timeout'), s('timeout'), s('timeout'), s('refused'), s('refused')])).toBe('unavailable')
  expect(doltState([s('refused'), s('timeout'), s('refused')])).toBe('ok')
  expect(doltState([s('timeout'), s('ok'), s('timeout'), s('ok'), s('timeout')])).toBe('slow')
})

test('pushSample keeps at most six samples and drops those older than five minutes', () => {
  let w: DoltSample[] = []
  for (let t = 0; t < 8; t++) w = pushSample(w, { t: t * 1000, kind: 'ok' })
  expect(w.length).toBe(6)
  const old = pushSample([{ t: 0, kind: 'timeout' }], { t: 6 * 60 * 1000, kind: 'ok' })
  expect(old).toEqual([{ t: 6 * 60 * 1000, kind: 'ok' }])
})

test('the shared entry is keyed by the session directory and a fresh one stops the probe', async () => {
  const clock = fakeClock()
  const s = stubHost()
  setOptions(withBeads(true))
  initSources(s.host, { now: clock.now, setTimer: clock.setTimer })
  s.storeData.set('shared:dolt:/work/repo', { value: 'unavailable', fetchedAt: clock.now() - 1000 })
  registerComponents(withBeads(true), s.host)
  await clock.advance(1)
  expect(runs(s.calls)).toBe(0)
  expect(readCached('dolt')).toBe('unavailable')
})

test('an entry shared by a session in another directory is not read', async () => {
  const { clock, s } = boot(withBeads(true))
  s.storeData.set('shared:dolt:/elsewhere', { value: 'unavailable', fetchedAt: clock.now() })
  await clock.advance(1)
  expect(readCached('dolt')).toBe('ok')
})

test('an old boolean shared entry neither crashes nor raises an alert', async () => {
  const clock = fakeClock()
  const s = stubHost()
  setOptions(withBeads(true))
  initSources(s.host, { now: clock.now, setTimer: clock.setTimer })
  s.storeData.set('shared:dolt:/work/repo', { value: false, fetchedAt: clock.now() - 1000 })
  registerComponents(withBeads(true), s.host)
  await clock.advance(1)
  expect(readCached('dolt')).toBe(false)

  const dolt = ALERT_ITEMS.filter(i => i.id.startsWith('dolt'))
  const inputs = { dolt: readCached('dolt') as never, thresholds: DEFAULT_OPTIONS.alerts.thresholds, now: 0 }
  expect(dolt.some(i => i.condition(inputs))).toBe(false)
})

test('a down plugin store falls back to the session window', async () => {
  const { clock, s } = boot(withBeads(true), [REFUSED, REFUSED])
  s.storeFail.on = true
  await clock.advance(1)
  await tick(clock, 1)
  expect(readCached('dolt')).toBe('unavailable')
})
