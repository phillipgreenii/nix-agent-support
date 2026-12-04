// Node tests of the control mod's register module: the listener-exit path of session.start, driven
// through a fake engine `$` (the real engine is not available under plain node).
// Run: node --experimental-strip-types --test (the nix check pg-claude-control-mod-node-tests).
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { register } from './register'

// The engine's real shape: output pieces are yielded; the exit ({ code, signal }) is the stream's
// RETURN value (ProcessSpawnResult), never a yielded piece.
type Out = { stream: 'stdout' | 'stderr'; text: string }
type Exit = { code: number | null; signal?: string | null }
type Piece = Out | Exit

// run drives session.start with a fake engine whose listener child yields the given pieces per
// spawn (a spawn past the script hangs forever), and returns once `settle` ms pass quietly.
async function run(scripts: Piece[][]) {
  const events: Record<string, any>[] = []
  const handlers: Record<string, (...a: any[]) => any> = {}
  register(((name: string, fn: (...a: any[]) => any) => {
    handlers[name] = fn
  }) as any)
  let spawns = 0
  let sleeps = 0
  const pauses: number[] = []
  const rejections: unknown[] = []
  const onRej = (r: unknown) => rejections.push(r)
  process.on('unhandledRejection', onRej)
  const $ = {
    env: { get: async (k: string) => (k === 'PG_CLAUDE_CONTROL_STATE_DIR' ? '/tmp/pgcc-register-test' : undefined) },
    clock: {
      now: () => Date.now(),
      sleep: async (ms: number) => {
        sleeps++
        pauses.push(ms)
      },
    },
    fs: { read: async () => '', write: async () => undefined },
    process: {
      run: async (argv: string[], init?: { stdin?: string }) => {
        if (argv[0] === 'tee' && init?.stdin) events.push(JSON.parse(init.stdin))
        return { exitCode: 0 }
      },
      spawn: () => {
        const pieces = scripts[spawns++]
        return (async function* () {
          if (!pieces) await new Promise(() => {})
          else {
            let exit: Exit = { code: null, signal: null }
            for (const p of pieces) {
              if ('stream' in p) yield p
              else exit = { signal: null, ...p }
            }
            return exit
          }
        })()
      },
    },
    plugin: { root: '/nonexistent' },
    turn: { abort: async () => undefined },
    prompt: { submit: async () => undefined, read: async () => '' },
    command: { run: async () => undefined },
  }
  await handlers['session.start']($, { sessionId: 's' }, async (e: unknown) => e)
  await new Promise(r => setTimeout(r, 200))
  process.off('unhandledRejection', onRej)
  return { spawns, sleeps, pauses, rejections, events }
}

test('a listener that refuses the inbox directory is not respawned', async () => {
  const r = await run([[{ stream: 'stderr', text: 'inbox_dir_refused: /x\n' }, { code: 20 }]])
  assert.deepEqual(r.rejections, [])
  assert.equal(r.spawns, 1)
  assert.equal(r.sleeps, 0)
})

test('a listener that exits 20 without a stderr line is not respawned', async () => {
  const r = await run([[{ code: 20 }]])
  assert.deepEqual(r.rejections, [])
  assert.equal(r.spawns, 1)
  assert.equal(r.sleeps, 0)
})

test('a listener that exits otherwise is respawned after the pause', async () => {
  const r = await run([[{ code: 1 }]])
  assert.deepEqual(r.rejections, [])
  assert.equal(r.sleeps, 1)
  assert.equal(r.spawns, 2)
})

test('listener exit events carry the pid, exit code and a bounded stderr tail', async () => {
  const noisy = (n: number): Piece[] => [
    { stream: 'stderr', text: 'listener_started: 4242\n' },
    ...Array.from({ length: 8 }, (_, i): Piece => ({ stream: 'stderr', text: `line ${i}${'x'.repeat(n)}\n` })),
    { stream: 'stderr', text: 'partial no newline' },
    { code: 3 },
  ]
  const r = await run(Array.from({ length: 6 }, () => noisy(400)))
  const exits = r.events.filter(e => e.event === 'listener.exit')
  assert.equal(exits.length, 6)
  const last = exits[5]
  assert.equal(last.pid, '4242')
  assert.equal(last.exit, 3)
  assert.equal(last.tries, 6)
  assert.ok(last.stderrTail.length <= 1024)
  assert.ok(last.stderrTail.endsWith('partial no newline'))
  assert.ok(last.stderrTail.split('\n').length <= 5)
})

test('a listener ended by a signal records the signal and a null exit code', async () => {
  const r = await run(Array.from({ length: 6 }, () => [{ code: null, signal: 'SIGTERM' }] as Piece[]))
  const exits = r.events.filter(e => e.event === 'listener.exit')
  assert.equal(exits[5].exit, null)
  assert.equal(exits[5].signal, 'SIGTERM')
})

test('a listener that keeps exiting is respawned past the sixth exit, with no pause above 5 minutes', async () => {
  const r = await run(Array.from({ length: 12 }, () => [{ code: 1 }] as Piece[]))
  assert.deepEqual(r.rejections, [])
  assert.equal(r.events.filter(e => e.event === 'listener.gave_up').length, 0)
  assert.ok(r.spawns > 7) // the sixth exit no longer ends the respawning
  assert.ok(r.pauses.length > 6)
  assert.ok(r.pauses.every(p => p <= 300_000))
  assert.ok(r.pauses.some(p => p > 15_000)) // the pause grows past the old 15 s cap
})
