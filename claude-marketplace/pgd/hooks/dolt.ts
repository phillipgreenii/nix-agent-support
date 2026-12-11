import { record } from './metrics'
import { log } from './log'
import { defineSource, refresh } from './source'
import type { ModApi, PgdOptions } from './types'

// The dolt availability probe: `bd -C <session cwd> dolt test` (a connection test of the beads
// server) with a five-second timeout, polled at most every 30 seconds, always (it feeds the alert
// row, which survives a collapsed band). It is defined only by the beads component, so with the
// flag off there is no probe, no timer and no alert.
//
// The probe classifies each run instead of treating every failure alike:
//  - ok: exit 0.
//  - refused: a non-zero exit whose output says "Connection failed" (the server is not reachable).
//  - none: a non-zero exit that says there is no beads workspace (or none usable in this mode). The
//    session has no beads connection information, so the answer is "nothing to say": no alert, and
//    the run is not a sample.
//  - timeout: the run was rejected for taking longer than the timeout.
//  - unknown: any other exit or rejection (bd missing, a reworded message). Logged and counted,
//    never a sample, so a changed bd message cannot bring the false alarms back.
//
// The cached value is the small derived state (DoltState), so change detection redraws only when
// the state changes. The history behind it is a window of the last DOLT_WINDOW_SAMPLES samples
// no older than DOLT_WINDOW_MS, kept in memory per session (a shared read-modify-write window would
// lose samples; the shared store is last-writer-wins). The state is:
//  - unavailable: the last two samples are both refused (a success clears it at once).
//  - slow: at least DOLT_SLOW_TIMEOUTS of the window's samples are timeouts. One timeout never alerts.
//  - ok: otherwise.
// The probe never rejects: a rejection doubles the source's delay, which would stretch the 30 second
// sampling the window assumes. Failures are logged and counted here instead (pgd_fetch_errors_total
// with a kind label). The shared entry is keyed by the session's working directory, so sessions in
// different workspaces never share a history.
export const DOLT_INTERVAL_MS = 30_000
export const DOLT_TIMEOUT_MS = 5_000
export const DOLT_WINDOW_SAMPLES = 6
export const DOLT_WINDOW_MS = 5 * 60 * 1000
export const DOLT_SLOW_TIMEOUTS = 3
export const DOLT_REFUSED_STREAK = 2

export type DoltOutcome = 'ok' | 'refused' | 'timeout' | 'none' | 'unknown'
export type DoltState = 'ok' | 'unavailable' | 'slow' | 'none'
export type DoltSample = { t: number; kind: 'ok' | 'refused' | 'timeout' }

const NO_WORKSPACE = /no active beads workspace|no beads project|not supported in embedded/i
const REFUSED = /connection failed/i
const TIMEOUT = /timeout|timed out|ETIMEDOUT/i

function textOf(x: unknown): string {
  const o = (x ?? {}) as { stdout?: unknown; stderr?: unknown; message?: unknown; name?: unknown }
  return [o.stdout, o.stderr, o.message, o.name].map(v => (typeof v === 'string' ? v : '')).join('\n')
}

function exitOf(x: unknown): number | undefined {
  const c = x as { exitCode?: unknown; code?: unknown } | undefined
  return typeof c?.exitCode === 'number' ? c.exitCode : typeof c?.code === 'number' ? c.code : undefined
}

// Classify one finished run (a result) or one rejection (a thrown value).
export function classifyDolt(result: unknown, rejected: boolean): DoltOutcome {
  if (rejected) return TIMEOUT.test(textOf(result)) ? 'timeout' : 'unknown'
  const code = exitOf(result)
  if (code === 0) return 'ok'
  if (typeof code !== 'number') return 'unknown'
  const text = textOf(result)
  if (NO_WORKSPACE.test(text)) return 'none'
  if (REFUSED.test(text)) return 'refused'
  return 'unknown'
}

// The state the window shows: unavailable beats slow, an empty window is ok.
export function doltState(window: DoltSample[]): DoltState {
  const last = window.slice(-DOLT_REFUSED_STREAK)
  if (last.length === DOLT_REFUSED_STREAK && last.every(s => s.kind === 'refused')) return 'unavailable'
  if (window.filter(s => s.kind === 'timeout').length >= DOLT_SLOW_TIMEOUTS) return 'slow'
  return 'ok'
}

// Append a sample, then drop what is outside the window.
export function pushSample(window: DoltSample[], sample: DoltSample): DoltSample[] {
  return [...window, sample].filter(s => s.t >= sample.t - DOLT_WINDOW_MS).slice(-DOLT_WINDOW_SAMPLES)
}

let window: DoltSample[] = []
let workspaceDir: string | undefined
let nowFn: () => number = () => Date.now()

// Tests hand in the fake clock the source layer runs on, so sample ages follow it.
export function setDoltClock(fn: () => number): void {
  nowFn = fn
}

export async function probeDolt(host: ModApi, now: () => number = nowFn): Promise<DoltState> {
  const cwd = workspaceDir ?? String((await host.session?.cwd?.()) ?? '')
  let outcome: DoltOutcome
  try {
    const r = await host.process.run(['bd', '-C', cwd, 'dolt', 'test'], { timeoutMs: DOLT_TIMEOUT_MS })
    outcome = classifyDolt(r, false)
  } catch (err) {
    outcome = classifyDolt(err, true)
  }
  if (outcome === 'none') {
    window = []
    return 'none'
  }
  if (outcome === 'unknown' || outcome === 'refused' || outcome === 'timeout') {
    record('pgd_fetch_errors_total', 1, { source: 'dolt', kind: outcome })
    log('warn', 'dolt', 'probe failed', outcome)
  }
  if (outcome !== 'unknown') window = pushSample(window, { t: now(), kind: outcome })
  return doltState(window)
}

export function startDolt(_options: PgdOptions, host: ModApi): void {
  window = []
  workspaceDir = undefined
  defineSource<DoltState>({
    id: 'dolt',
    intervalMs: DOLT_INTERVAL_MS,
    shared: { key: () => workspaceDir },
    feeds: ['alert'],
    fetch: ({ host: h }) => probeDolt(h),
  })
  void Promise.resolve(host.session?.cwd?.())
    .then(dir => {
      workspaceDir = typeof dir === 'string' && dir !== '' ? dir : undefined
      if (workspaceDir !== undefined) refresh('dolt', { force: true })
    })
    .catch(() => {})
}
