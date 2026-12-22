// run.go: the "run" verb — the real work. Runs the health checks
// (checks.go) over EVERY ccpool pool (pools.go: the ambient pool plus each
// registered role pool, bead pg2-bkzrc), applies the "nothing new" dedup rule (dedup.go) against
// pg-connector's every-non-closed-escalated-bead dedup query (connector.go's
// defaultDedupQuery, NOT the ready-only escalated-work triager query), files/updates a
// bd issue on a genuine finding, and signals the caller via one of the
// four documented exit codes [Binding decisions: "Exit codes"
// paragraph]:
//
//	0 clean       -- every sub-check ran cleanly; nothing new to report,
//	                 or every new finding was successfully filed/updated
//	                 (every bd write it needed succeeded).
//	2 usage error -- a cobra-level flag/arg problem (see main.go's run()).
//	3 total failure -- every sub-check's own ccpool dependency was
//	                 unreachable (neither produced a result); this run
//	                 writes nothing at all -- no snapshot update, no bd
//	                 call [design: "Exit codes" paragraph].
//	5 partial     -- at least one sub-check was attempted and actually
//	                 degraded (its ccpool dependency was unreachable for
//	                 --degraded-threshold CONSECUTIVE runs, the
//	                 pg-connector dedup query itself failed, a bd write
//	                 for a finding failed, or the
//	                 last-run snapshot could not be persisted), while at
//	                 least one other sub-check (or the dedup query, when
//	                 reached) produced a result; this run proceeds with
//	                 whatever succeeded, and any bead it files/updates
//	                 carries a note about which sub-check was skipped or
//	                 degraded [design: same paragraph]. A snapshot that
//	                 cannot be saved is degraded, not merely warned about:
//	                 every later run would see "no baseline" and the
//	                 drift/never-prompted checks would stay silently inert
//	                 (pg2-d845f), and the handler discards stderr on
//	                 exit 0, so only a non-zero exit surfaces it. A failed bd
//	                 write for a finding (create, metadata update or comment
//	                 through pg-connector) is degraded for the same reason:
//	                 the finding was not filed, so the run must not exit 0.
//	                 The zombie-drift finding is edge-triggered against the
//	                 saved baseline, so when its filing fails (or the dedup
//	                 query fails before any filing) the snapshot's zombie
//	                 baseline is rolled back to the previous run's, and the
//	                 next run derives the finding again.
//
// A single ccpool failure is NOT enough for exit 5 (pg2-zzf54): a killed call
// is retried once, and a sub-check that still fails is logged to stderr and
// counted in the snapshot (snapshot.Degraded). Only a sub-check that has
// failed --degraded-threshold runs in a row degrades the exit code. The
// snapshot-persist and dedup-query failures stay immediate: the first
// disables every later comparison, and the second drops findings that a
// later run could no longer re-derive.
//
// Unlike pg-router-probe's own run.go, this binary's sub-checks are
// never individually "unconfigured" -- they always attempt a ccpool call
// per pool on every invocation, so there is no skipped/degraded split here: a
// sub-check either ran (ranAny=true, no entry in degraded) or it failed
// outright (an entry in degraded). This packet's own implementation
// choice; no design citation for the configured/attempted distinction
// itself (mirroring pg-router-probe's own disclaimer on the same point).
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

func defaultSnapshotPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ".ccpool-probe-snapshot.json"
	}
	return filepath.Join(home, ".local", "state", "ccpool-probe", "snapshot.json")
}

// runOptions is every "run" flag value, gathered before runProbe is
// called.
type runOptions struct {
	// degradedThreshold is how many consecutive runs a ccpool sub-check
	// must degrade before the run exits 4; values below 1 act as 1.
	degradedThreshold  int
	ccpoolTimeout      time.Duration
	pgConnectorTimeout time.Duration
	snapshotPath       string
	// dedupQuery is the named pg-connector query the dedup check lists
	// existing beads through; see connector.go's defaultDedupQuery.
	dedupQuery string
	// connectorBackend is the pg-connector backend instance name every
	// pg-connector call passes as --backend (connector.go).
	connectorBackend string
	// registryDir overrides the ccpool pool-registry directory pools.go
	// reads; "" = resolve it the way ccpool does.
	registryDir string
}

// runDeps is every external side effect runProbe performs, gathered into
// one struct so a test can override just the ones it cares about without
// a real ccpool/pg-connector binary or real filesystem snapshot I/O.
// newRunCmd wires the real implementations; run_test.go overrides them
// directly.
type runDeps struct {
	now                 func() time.Time
	listPools           func(registryDir string, warn func(string)) []poolRef
	listNeedsInput      func(ctx context.Context, pool poolRef, warn func(string)) ([]ccpoolSessionRow, error)
	listAllPoolSessions func(ctx context.Context, pool poolRef, warn func(string)) ([]ccpoolSessionRow, error)
	listEscalated       func(ctx context.Context, query string, warn func(string)) ([]connectorIssue, error)
	createIssue         func(ctx context.Context, title string, labels []string, metadata map[string]string, description string, warn func(string)) (connectorIssue, error)
	updateMetadata      func(ctx context.Context, id string, metadata map[string]string, warn func(string)) error
	comment             func(ctx context.Context, id, body string, warn func(string)) error
}

// defaultRunDeps wires the real implementations; backend is the pg-connector
// backend instance name every connector call passes as --backend
// (runOptions.connectorBackend).
func defaultRunDeps(backend string) runDeps {
	return runDeps{
		now:       time.Now,
		listPools: discoverPools,
		listNeedsInput: func(ctx context.Context, pool poolRef, warn func(string)) ([]ccpoolSessionRow, error) {
			return listCcpoolSessions(ctx, pool.Dir, "needs_input", warn)
		},
		listAllPoolSessions: func(ctx context.Context, pool poolRef, warn func(string)) ([]ccpoolSessionRow, error) {
			return listCcpoolSessions(ctx, pool.Dir, "", warn)
		},
		listEscalated: func(ctx context.Context, query string, warn func(string)) ([]connectorIssue, error) {
			return listEscalated(ctx, backend, query, warn)
		},
		createIssue: func(ctx context.Context, title string, labels []string, metadata map[string]string, description string, warn func(string)) (connectorIssue, error) {
			return createIssue(ctx, backend, title, labels, metadata, description, warn)
		},
		updateMetadata: func(ctx context.Context, id string, metadata map[string]string, warn func(string)) error {
			return updateIssueMetadata(ctx, backend, id, metadata, warn)
		},
		comment: func(ctx context.Context, id, body string, warn func(string)) error {
			return commentIssue(ctx, backend, id, body, warn)
		},
	}
}

// defaultDegradedThreshold is the --degraded-threshold default: three
// consecutive degraded runs of the same sub-check before exit 5.
const defaultDegradedThreshold = 3

// needsInputKey and zombieDriftKey name a per-pool sub-check in
// snapshot.Degraded.
func needsInputKey(pool poolRef) string  { return "needs-input[pool " + pool.Label + "]" }
func zombieDriftKey(pool poolRef) string { return "zombie-drift[pool " + pool.Label + "]" }

func newRunCmd() *cobra.Command {
	opts := runOptions{
		degradedThreshold:  defaultDegradedThreshold,
		ccpoolTimeout:      10 * time.Second,
		pgConnectorTimeout: 30 * time.Second,
		snapshotPath:       defaultSnapshotPath(),
		dedupQuery:         defaultDedupQuery,
		connectorBackend:   defaultPgConnectorBackend,
	}
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Run the two health checks, filing/updating an escalated bd issue on a real finding",
		Args:  cobra.NoArgs,
	}
	cmd.Flags().DurationVar(&opts.ccpoolTimeout, "ccpool-timeout", opts.ccpoolTimeout, "explicit timeout for each ccpool subprocess call (list)")
	cmd.Flags().IntVar(&opts.degradedThreshold, "degraded-threshold", opts.degradedThreshold, "consecutive runs a ccpool sub-check must degrade (after one retry of a killed call) before the run exits 4; an earlier failure is only logged to stderr")
	cmd.Flags().DurationVar(&opts.pgConnectorTimeout, "pg-connector-timeout", opts.pgConnectorTimeout, "explicit timeout for each pg-connector subprocess call (list/create/update/comment)")
	cmd.Flags().StringVar(&opts.registryDir, "registry-dir", opts.registryDir, "ccpool pool-registry directory listing every pool to scan (default: CCPOOL_REGISTRY_DIR, else $XDG_STATE_HOME/ccpool/pools.d)")
	cmd.Flags().StringVar(&opts.dedupQuery, "dedup-query", opts.dedupQuery, "named pg-connector query listing every non-closed escalated bead (open, in_progress, blocked, deferred, human-labeled) for the dedup check; MUST NOT be the ready-only triager dispatch query")
	cmd.Flags().StringVar(&opts.connectorBackend, "connector-backend", opts.connectorBackend, "pg-connector backend instance name passed as --backend on every pg-connector call (a suffixed registration of the beads backend, e.g. pg-connector-issue-beads-zr, once the unsuffixed one is dropped)")
	cmd.Flags().StringVar(&opts.snapshotPath, "snapshot-path", opts.snapshotPath, "path to this probe's own persisted last-run snapshot")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if opts.degradedThreshold < 1 {
			return usageErrorf("run: --degraded-threshold must be at least 1")
		}
		if opts.connectorBackend == "" {
			return usageErrorf("run: --connector-backend must not be empty")
		}
		return runProbe(cmd, opts, defaultRunDeps(opts.connectorBackend))
	}
	return cmd
}

// runProbe is the orchestration entry point, kept separate from RunE so
// run_test.go can drive it directly with a fake runDeps.
func runProbe(cmd *cobra.Command, opts runOptions, deps runDeps) error {
	ctx := cmd.Context()
	stderr := cmd.ErrOrStderr()
	warn := func(msg string) { fmt.Fprintln(stderr, "ccpool-probe: "+msg) }

	prevSnap, hadPrev := loadSnapshot(opts.snapshotPath)
	if !hadPrev {
		warn(fmt.Sprintf("no usable prior snapshot at %s; treating as no baseline", opts.snapshotPath))
	}

	// withCcpoolTimeout derives a FRESH, independent deadline for each
	// individual ccpool subprocess call -- "every external call in run
	// MUST carry an explicit timeout" [Binding decisions].
	withCcpoolTimeout := func(parent context.Context) (context.Context, context.CancelFunc) {
		return context.WithTimeout(parent, opts.ccpoolTimeout)
	}

	// callCcpool runs one ccpool list call under a FRESH per-call deadline
	// and retries it ONCE, with a fresh deadline, when the call was killed
	// (errCcpoolKilled: the per-call timeout or a signal). A single kill on
	// an overloaded host is the dominant failure mode (pg2-zzf54); the retry
	// is bounded so a wedged ccpool costs at most two deadlines per call.
	callCcpool := func(what string, call func(ctx context.Context) ([]ccpoolSessionRow, error)) ([]ccpoolSessionRow, error) {
		cctx, cancel := withCcpoolTimeout(ctx)
		rows, err := call(cctx)
		cancel()
		if err != nil && errors.Is(err, errCcpoolKilled) && ctx.Err() == nil {
			warn(fmt.Sprintf("%s: ccpool call killed; retrying once", what))
			cctx, cancel = withCcpoolTimeout(ctx)
			rows, err = call(cctx)
			cancel()
		}
		return rows, err
	}

	var findings []finding
	// degraded holds failures that exit 5 immediately (snapshot persist,
	// dedup query). failures holds the per-pool ccpool sub-check failures,
	// which exit 5 only once their consecutive count reaches the threshold;
	// those that have are collected in persistent.
	var degraded, persistent []string
	type subcheckFailure struct{ key, msg string }
	var failures []subcheckFailure
	ranAny := false

	pools := deps.listPools(opts.registryDir, warn)

	// Sub-check 1: ccpool sessions stuck in needs_input, per pool.
	for _, pool := range pools {
		niRows, err := callCcpool(needsInputKey(pool), func(cctx context.Context) ([]ccpoolSessionRow, error) {
			return deps.listNeedsInput(cctx, pool, warn)
		})
		if err != nil {
			failures = append(failures, subcheckFailure{needsInputKey(pool), fmt.Sprintf("needs-input[pool %s]: %v", pool.Label, err)})
			continue
		}
		ranAny = true
		findings = append(findings, checkNeedsInput(pool, niRows)...)
	}

	// Sub-check 2: working-and-dead zombie-count drift (one count summed
	// over every pool) and sub-check 3: live sessions stuck in ready
	// (per pool), both fed by one full list per pool.
	prevReady := make(map[string]bool, len(prevSnap.ReadySeen))
	for _, k := range prevSnap.ReadySeen {
		prevReady[k] = true
	}
	var readySeen []string
	zombieTotal := 0
	var perPool []string
	var failedPools []poolRef
	for _, pool := range pools {
		allRows, err := callCcpool(zombieDriftKey(pool), func(cctx context.Context) ([]ccpoolSessionRow, error) {
			return deps.listAllPoolSessions(cctx, pool, warn)
		})
		if err != nil {
			failures = append(failures, subcheckFailure{zombieDriftKey(pool), fmt.Sprintf("zombie-drift[pool %s]: %v", pool.Label, err)})
			failedPools = append(failedPools, pool)
			continue
		}
		ranAny = true
		n := countZombieSessions(allRows)
		zombieTotal += n
		perPool = append(perPool, fmt.Sprintf("%s=%d", pool.Label, n))
		npFindings, ready := checkNeverPrompted(pool, allRows, prevReady)
		findings = append(findings, npFindings...)
		readySeen = append(readySeen, ready...)
	}
	// A pool whose list failed this run has no fresh ready observation:
	// carry its previous keys forward rather than forgetting them, so one
	// flaky listing cannot reset a never-prompted session's two-run clock.
	for _, k := range prevSnap.ReadySeen {
		for _, fp := range failedPools {
			if strings.HasPrefix(k, fp.Label+"\x00") {
				readySeen = append(readySeen, k)
				break
			}
		}
	}

	// zombieCount/consecutiveGrowth default to the PREVIOUS snapshot's own
	// values -- if this sub-check degrades (for ANY pool: a partial sum
	// would read as a false drop), the persisted snapshot below must not
	// clobber the last real baseline with a number it never observed
	// [design: "Snapshot robustness" paragraph, generalized to every run,
	// not only the broken-snapshot-file path].
	zombieCount := prevSnap.ZombieCount
	consecutiveGrowth := prevSnap.ZombieConsecutiveGrowth
	// zombieAtBaseline is true only when every pool was counted this run and
	// the total is at or below the persisted baseline: the condition under
	// which open zombie-count beads are resolved (resolve.go).
	zombieAtBaseline := false
	if len(failedPools) == 0 && len(pools) > 0 {
		zombieCount = zombieTotal
		zombieAtBaseline = hadPrev && zombieCount <= prevSnap.ZombieCount
		var f *finding
		f, consecutiveGrowth = checkZombieDrift(hadPrev, prevSnap.ZombieCount, zombieCount, prevSnap.ZombieConsecutiveGrowth)
		if f != nil {
			f.Evidence += "\nper_pool: " + strings.Join(perPool, ", ")
			findings = append(findings, *f)
		}
	}

	failureMsgs := make([]string, 0, len(failures))
	for _, f := range failures {
		failureMsgs = append(failureMsgs, f.msg)
	}

	if !ranAny {
		// Total failure: every sub-check unreachable. Writes nothing --
		// no snapshot update, no bd call [design: "Exit codes" paragraph,
		// "writes nothing"]. Deliberately NOT subject to the consecutive
		// threshold: with nothing reachable there is no result to carry
		// forward, and the run cannot persist the counters.
		return totalFailureErrorf("run: every sub-check unreachable: %s", strings.Join(failureMsgs, "; "))
	}

	// Consecutive-degraded bookkeeping (pg2-zzf54): a sub-check that failed
	// this run is one higher than last run's count; one that succeeded (or
	// was not attempted) drops out. Only counts that reached the threshold
	// degrade the exit code; the rest are logged and carried in the
	// snapshot.
	threshold := max(opts.degradedThreshold, 1)
	nextDegraded := map[string]int{}
	for _, f := range failures {
		n := prevSnap.Degraded[f.key] + 1
		nextDegraded[f.key] = n
		if n >= threshold {
			persistent = append(persistent, f.msg+fmt.Sprintf(" (degraded %d runs in a row)", n))
		} else {
			warn(fmt.Sprintf("sub-check degraded, not yet reported (%d of %d consecutive runs): %s", n, threshold, f.msg))
		}
	}
	if len(nextDegraded) == 0 {
		nextDegraded = nil
	}

	snap := snapshot{
		ZombieCount:             zombieCount,
		ZombieConsecutiveGrowth: consecutiveGrowth,
		CheckedAt:               deps.now().UTC().Format(time.RFC3339),
		ReadySeen:               readySeen,
		Degraded:                nextDegraded,
	}
	snapSaved := true
	if err := saveSnapshot(opts.snapshotPath, snap); err != nil {
		snapSaved = false
		// A snapshot that cannot be persisted silently disables the drift
		// and never-prompted checks (every later run sees "no baseline";
		// pg2-d845f), so it is a degraded sub-check: exit 5 after the
		// findings are filed (their bodies carry this note), not merely a
		// stderr warning nobody reads. Appended BEFORE skippedNote is
		// computed so the filed bodies mention it.
		warn(fmt.Sprintf("failed to persist snapshot %s: %v", opts.snapshotPath, err))
		degraded = append(degraded, fmt.Sprintf("snapshot: persist %s: %v", opts.snapshotPath, err))
	}

	// The filed-bead note lists every failure this run saw, including those
	// still below the threshold: it is context for the reader, not an exit
	// signal.
	skippedNote := strings.Join(append(append([]string{}, failureMsgs...), degraded...), "; ")
	// exitReasons is everything that degrades the exit code.
	exitReasons := func() string { return strings.Join(append(append([]string{}, persistent...), degraded...), "; ") }

	// withPgTimeout derives a FRESH, independent deadline for each
	// individual pg-connector subprocess call below -- same requirement as
	// withCcpoolTimeout above, just applied at the call site here instead
	// of a shared helper, since there are 1..N such calls per run (one
	// list, then one create/update+comment PER finding) rather than one
	// call per sub-check.
	withPgTimeout := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(ctx, opts.pgConnectorTimeout)
	}

	// rollbackZombieBaseline re-saves the snapshot with the PREVIOUS zombie
	// baseline (count and growth streak) when a zombie-drift finding could not
	// be filed. The drift band is edge-triggered against that baseline, so
	// leaving the new count in place would make the next run compare the
	// count with itself and never derive the finding again; with the old
	// baseline restored, the next run derives it again and retries the write.
	// The other snapshot-derived check, never-prompted, needs no rollback: its
	// ready keys stay saved, so the next run still sees the session in both
	// observations and re-derives the finding.
	rollbackZombieBaseline := func() {
		if !snapSaved {
			return // nothing new was persisted, so the old baseline is intact
		}
		snap.ZombieCount = prevSnap.ZombieCount
		snap.ZombieConsecutiveGrowth = prevSnap.ZombieConsecutiveGrowth
		if err := saveSnapshot(opts.snapshotPath, snap); err != nil {
			warn(fmt.Sprintf("failed to restore zombie baseline in snapshot %s: %v", opts.snapshotPath, err))
			degraded = append(degraded, fmt.Sprintf("snapshot: restore zombie baseline %s: %v", opts.snapshotPath, err))
		}
	}
	hasZombieFinding := false
	for _, f := range findings {
		if f.Kind == kindZombieDrift {
			hasZombieFinding = true
		}
	}

	// A run with no findings still lists the open beads when the zombie
	// count was fully observed: it stamps the rule uid on a zombie-count
	// bead lacking it and resolves one whose count has fallen back.
	zombieSweep := len(failedPools) == 0 && len(pools) > 0
	if len(findings) > 0 || zombieSweep {
		listCtx, cancel := withPgTimeout()
		existing, err := deps.listEscalated(listCtx, opts.dedupQuery, warn)
		cancel()
		if err != nil && len(findings) == 0 {
			// Nothing to file; the sweep retries on the next run.
			warn(fmt.Sprintf("zombie-count sweep skipped: dedup query: %v", err))
		} else if err != nil {
			// Not added to `skippedNote` (already computed) -- this run is
			// returning immediately, no bead is filed/updated on this
			// path.
			degraded = append(degraded, fmt.Sprintf("dedup query: %v", err))
			if hasZombieFinding {
				rollbackZombieBaseline()
			}
			return partialErrorf("run: partial (%s)", exitReasons())
		}
		zombieFilingFailed := false
		for _, f := range findings {
			action, match := decideAction(f, existing)
			// fail records one failed bd write: it degrades the exit (a
			// finding that was not filed must not exit 0) and, for the
			// edge-triggered zombie finding, marks the baseline for rollback.
			fail := func(what string, err error) {
				warn(fmt.Sprintf("failed to %s: %v", what, err))
				degraded = append(degraded, fmt.Sprintf("%s: %v", what, err))
				if f.Kind == kindZombieDrift {
					zombieFilingFailed = true
				}
			}
			body := renderBody(f, deps.now(), skippedNote)
			switch action {
			case actionCreate:
				createCtx, cancel := withPgTimeout()
				_, err := deps.createIssue(createCtx, escalationTitle(f), []string{"escalated"}, trackedMetadata(f), body, warn)
				cancel()
				if err != nil {
					fail("create bd issue for "+f.Fingerprint, err)
				}
			case actionUpdate:
				updateCtx, cancel := withPgTimeout()
				err := deps.updateMetadata(updateCtx, match.ID, trackedMetadata(f), warn)
				cancel()
				if err != nil {
					fail(fmt.Sprintf("update bd issue %s for %s", match.ID, f.Fingerprint), err)
				}
				commentCtx, cancel2 := withPgTimeout()
				err = deps.comment(commentCtx, match.ID, body, warn)
				cancel2()
				if err != nil {
					fail(fmt.Sprintf("comment on bd issue %s for %s", match.ID, f.Fingerprint), err)
				}
			case actionSkip:
				// Nothing new -- no write [Binding decisions: "'Nothing
				// new' rule"].
			}
		}
		if zombieFilingFailed {
			rollbackZombieBaseline()
		}
		if err == nil && zombieSweep {
			for _, w := range sweepZombieBeads(existing, zombieAtBaseline, deps.now()) {
				var werr error
				if w.comment != "" {
					cctx, c1 := withPgTimeout()
					werr = deps.comment(cctx, w.id, w.comment, warn)
					c1()
				}
				if werr == nil {
					mctx, c2 := withPgTimeout()
					werr = deps.updateMetadata(mctx, w.id, w.metadata, warn)
					c2()
				}
				if werr != nil {
					warn(fmt.Sprintf("failed to sweep zombie-count bd issue %s: %v", w.id, werr))
					degraded = append(degraded, fmt.Sprintf("sweep zombie-count bd issue %s: %v", w.id, werr))
				}
			}
		}
	}

	if len(degraded) > 0 || len(persistent) > 0 {
		return partialErrorf("run: partial (%s)", exitReasons())
	}
	return nil
}

// escalationTitle renders a short, deterministic title for a brand-new
// bead — no design citation for the exact title text (the body template
// is what design specifies; the title is this packet's own choice).
func escalationTitle(f finding) string {
	return fmt.Sprintf("ccpool-probe: %s", f.Summary)
}
