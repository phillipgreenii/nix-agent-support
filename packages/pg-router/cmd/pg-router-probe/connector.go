// connector.go: this probe's own subprocess wrapper around
// `pg-connector issue ...` — every call here passes
// --backend <instance> (default pg-connector-issue-beads, --connector-backend
// overrides) [design: Purpose, "Bead identity and schema" intro,
// "Architecture" diagram's MUT node] and NEVER sets
// PG_CONNECTOR_ISSUE_BEADS_DIR itself. The tracker is selected by which
// registered pg-connector instance --backend names (the instance's registry
// command carries its own --beads-dir); this binary inherits its environment
// verbatim, so an unsuffixed registration with no --beads-dir still falls
// back to whatever env the caller set [design: "Tracker targeting"
// paragraphs 1-3, as amended by pg2-91y12].
//
// This is the same "one-shot exec, capture stdout/stderr separately,
// classify by exit code" shape as
// packages/pg-router-source-pg-connector/cmd/pg-router-source-pg-connector/exec.go,
// adapted from that adapter's read verbs (changes/sweep/list) to this
// probe's own write verbs (create/update/comment) plus its one read verb
// (list, used only for the dedup query [Binding decisions: "'Nothing
// new' rule" closing paragraph]).
package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/client"
	"github.com/phillipgreenii/x/cmdrun"
)

// defaultPgConnectorBackend is the backend instance name every call below
// pins to unless --connector-backend overrides it [design: Contract's
// "pg-connector's issue capability" bullet]. pg-connector can register one
// backend binary under several suffixed instance names (pg2-91y12), so a
// deployment that drops the unsuffixed registration names one of them.
const defaultPgConnectorBackend = "pg-connector-issue-beads"

// Every call below takes the backend instance name as an explicit
// parameter and passes it as --backend; the run verb threads it in from
// --connector-backend through runOptions (run.go defaultRunDeps), so there
// is no package-level mutable state.

// callConnector runs one pg-connector verb through the published client over
// the probe's runner seam (runnerOrExec), inheriting this process's
// environment verbatim (see this file's own header comment on how the
// tracker is selected). fanOut true runs a fan-out verb ("list"), accepting
// exits 0 and 5 (degraded but usable); false runs a targeted verb, accepting
// exit 0 only. A failure copies pg-connector's own captured stderr
// (if any) to warn, else the client error, and returns errConnectorFailed.
// The returned bytes are the raw stdout for a fan-out call and the envelope's
// result for a targeted one.
func callConnector(ctx context.Context, args []string, fanOut bool, warn func(string)) ([]byte, error) {
	var stderr []byte
	cl := client.Client{Run: func(ctx context.Context, call cmdrun.Call) cmdrun.Result {
		r := runnerOrExec()(ctx, call)
		stderr = r.Stderr
		return r
	}}
	var (
		out []byte
		err error
	)
	if fanOut {
		out, err = cl.FanOutStdout(ctx, args...)
	} else {
		out, err = cl.Targeted(ctx, args...)
	}
	if err != nil {
		if len(stderr) > 0 {
			warn(string(stderr))
		} else {
			warn(err.Error())
		}
		return nil, errConnectorFailed
	}
	return out, nil
}

var errConnectorFailed = errors.New("pg-router-probe: pg-connector call failed")

// connectorIssue is the subset of pg-connector's schema.Issue this probe
// needs from "issue create"/"issue list".
type connectorIssue struct {
	ID       string            `json:"id"`
	Labels   []string          `json:"labels"`
	Metadata map[string]string `json:"metadata"`
	// UpdatedAt (RFC3339, may be empty) orders closed predecessors: for a
	// closed bead it is effectively its close time (dedup.go's
	// newestClosedMatch).
	UpdatedAt string `json:"updated_at,omitempty"`
	// State is the issue's tracker status ("open", "deferred", ...).
	State string `json:"state,omitempty"`
	// DeferUntil (RFC3339, may be empty) is the time the bead is deferred
	// until; a future value means the deferral still hides the bead.
	DeferUntil string `json:"defer_until,omitempty"`
	// CloseReason is bd's close_reason on a closed bead ("" when absent).
	CloseReason string `json:"close_reason,omitempty"`
}

// defaultDedupQuery is the named pg-connector query this probe's dedup
// check runs by default (--dedup-query overrides it). It MUST be a query
// that returns EVERY non-closed escalated bead -- open, in_progress,
// blocked, deferred, and human-labeled -- NOT the triager's own
// dispatch query "escalated-work" ("ready --label escalated
// --exclude-label human"). That dispatch query is a ready-queue view: it
// drops a bead the moment it gains the human label, is claimed
// (in_progress), is deferred, or gains an open blocker. Using it for
// dedup let the probe file a second bead for a fingerprint a human-parked
// bead already held (pg2-dvkbh: pg2-imr6o duplicated pg2-68005 on
// 2026-09-29, the tick after pg2-68005 gained "human"). The deployment
// config (the pg-connector-issue-beads backend's queries block) MUST
// define this name as a bd "list" expression, e.g.
//
//	escalated-all = "list --label escalated --status open,in_progress,blocked,deferred"
const defaultDedupQuery = "escalated-all"

// The closed-predecessor query (--closed-dedup-query, pg2-3tt2e) is the
// COMPLEMENT of defaultDedupQuery: a named pg-connector query listing
// RECENTLY CLOSED escalated beads, so a re-firing alert whose previous
// bead was already closed gets a body reference to it. It has no default
// (empty disables the lookup); the deployment defines the name, e.g.
//
//	escalated-closed = "list --label escalated --status closed ..."
//
// It is run through the same listEscalated plumbing.

// listEscalated runs `pg-connector issue list --query <query>
// --backend pg-connector-issue-beads --output json` -- the dedup check's
// ONLY allowed data source [Binding decisions: "'Nothing new' rule"
// closing paragraph: "This check MUST run via pg-connector issue list
// ..., never bd search/bd list directly"]. query is the dedup query name
// (defaultDedupQuery unless overridden), see its doc comment for the
// required semantics. issue list's own exit-code
// scheme is the fan-out scheme (0 ok, 5 Degraded but usable) -- mirroring
// pg-router-source-pg-connector's own classifyExit for the same reason:
// list is a fan-out op, unlike create/update/comment below.
func listEscalated(ctx context.Context, backend, query string, warn func(string)) ([]connectorIssue, error) {
	out, err := callConnector(ctx, []string{
		"issue", "list",
		"--query", query,
		"--backend", backend,
		"--output", "json",
	}, true, warn)
	if err != nil {
		return nil, err
	}
	var env client.ListOutcome[connectorIssue]
	if err := json.Unmarshal(out, &env); err != nil {
		return nil, fmt.Errorf("pg-router-probe: decode issue list response: %w", err)
	}
	return env.Entities, nil
}

// metadataArgs renders a metadata map as one repeated --metadata k=v flag
// per entry.
//
// pg-connector's own --metadata flag (packages/pg-connector/cmd/pg-connector
// /issue.go) is pflag's StringToStringVar. Its Set() counts every "=" in the
// WHOLE flag value: with exactly one "=" it keeps the value verbatim, but
// with two or more (i.e. whenever the value ITSELF contains an "=", which
// every k=v pair here does once you count the flag's own leading "k=") it
// re-parses the whole value as one CSV row and splits on any UNQUOTED
// comma. grafanaAlertFingerprint's own wire format is
// "<rule-uid>|k1=v1,k2=v2,..." [fingerprint.go], so any finding with more
// than one label (in particular the "type" label that distinguishes
// pg-router-queue-depth-growing's pr.reconcile vs pr.changed instances)
// pushes the "=" count to 2+ and hits that CSV path -- pg-connector then
// shreds the fingerprint at its first comma and spills the remaining
// "key=value" fragments as bogus top-level metadata keys. Every affected
// bead's stored fingerprint collapses to just "<rule-uid>|__alert_rule_uid__
// =<rule-uid>" (that key always sorts first and its value always equals
// the rule uid), so two genuinely different alert instances (different
// "type") collapse to the SAME stored fingerprint and dedup.go's
// matchExisting can never tell them apart -- this is pg2-0gn0u's actual
// root cause: a metadata-transport bug, not an omission in fingerprint
// computation (grafanaAlertFingerprint already hashes every label it is
// given, "type" included; see fingerprint_test.go's
// TestGrafanaAlertFingerprintDistinguishesTypeLabel).
//
// The fix: CSV-encode the whole "k=v" token as a single field before
// handing it to pg-connector. A field with no comma/quote/newline comes
// back byte-for-byte unchanged (csv.Writer only quotes when needed), so
// this is a no-op for every existing simple case; a field containing
// commas gets wrapped in a quoted CSV field starting at position 0, which
// pflag's own csv.NewReader on the receiving end reads back as a single
// unsplit element -- reconstructing the original value exactly.
func metadataArgs(metadata map[string]string) []string {
	args := make([]string, 0, len(metadata)*2)
	for k, v := range metadata {
		args = append(args, "--metadata", csvEncodeMetadataPair(k, v))
	}
	return args
}

// csvEncodeMetadataPair renders "k=v" as a single RFC 4180 CSV field via
// encoding/csv, so it round-trips intact through pg-connector's pflag
// StringToStringVar parser (see metadataArgs' own doc comment above).
func csvEncodeMetadataPair(k, v string) string {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	if err := w.Write([]string{k + "=" + v}); err != nil {
		// A single well-formed Go string can only fail here on a writer
		// I/O error, which an in-memory bytes.Buffer never returns in
		// practice; fall back to the unencoded form rather than losing
		// the argument entirely.
		return k + "=" + v
	}
	w.Flush()
	return strings.TrimRight(buf.String(), "\n")
}

// createIssue runs `pg-connector issue create` with the given title,
// labels, metadata and description (the rendered body template becomes
// the issue's description on create; later updates append via comment,
// never overwrite it — see commentIssue below) [design: "Bead identity
// and schema" throughout; Binding decisions "Body template" closing
// sentence].
func createIssue(ctx context.Context, backend, title string, labels []string, metadata map[string]string, description string, warn func(string)) (connectorIssue, error) {
	args := []string{
		"issue", "create",
		"--title", title,
		"--description", description,
		"--backend", backend,
		"--output", "json",
	}
	for _, l := range labels {
		args = append(args, "--labels", l)
	}
	args = append(args, metadataArgs(metadata)...)

	// create's own exit-code scheme is the targeted-op scheme (0 success;
	// anything else is a failure worth surfacing) -- unlike list above, it
	// never returns a usable "degraded" partial result.
	out, err := callConnector(ctx, args, false, warn)
	if err != nil {
		return connectorIssue{}, err
	}
	var issue connectorIssue
	if err := json.Unmarshal(out, &issue); err != nil {
		return connectorIssue{}, fmt.Errorf("pg-router-probe: decode issue create result: %w", err)
	}
	return issue, nil
}

// updateIssueMetadata runs `pg-connector issue update <id> --metadata
// k=v ...`, merging/setting the given metadata keys on an existing bead —
// used to refresh the tracked comparison fields (state/severity/hash) a
// later run's dedup decision reads back via listEscalated.
func updateIssueMetadata(ctx context.Context, backend, id string, metadata map[string]string, warn func(string)) error {
	args := []string{
		"issue", "update", id,
		"--backend", backend,
		"--output", "json",
	}
	args = append(args, metadataArgs(metadata)...)
	_, err := callConnector(ctx, args, false, warn)
	return err
}

// undeferIssue runs `pg-connector issue update <id> --clear-defer`, adding
// `--status open` when reopen is true (the bead's status is deferred, so
// clearing the date alone would leave it hidden).
func undeferIssue(ctx context.Context, backend, id string, reopen bool, warn func(string)) error {
	args := []string{"issue", "update", id, "--clear-defer"}
	if reopen {
		args = append(args, "--status", "open")
	}
	args = append(args, "--backend", backend, "--output", "json")
	_, err := callConnector(ctx, args, false, warn)
	return err
}

// commentIssue runs `pg-connector issue comment <id> --body <body>` —
// later updates append via comment, never overwrite the body [design:
// "Body template" closing sentence].
func commentIssue(ctx context.Context, backend, id, body string, warn func(string)) error {
	args := []string{
		"issue", "comment", id,
		"--body", body,
		"--backend", backend,
		"--output", "json",
	}
	_, err := callConnector(ctx, args, false, warn)
	return err
}
