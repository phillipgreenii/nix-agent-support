package main

import (
	"fmt"
	"strings"

	"github.com/phillipgreenii/pb/internal/run"
	"github.com/phillipgreenii/pb/internal/unstick"
	"github.com/spf13/cobra"
)

// supportRequestHelper is the support-request helper binary the verb runs.
const supportRequestHelper = "support-request"

func newUnstickWithdrawOrphansCmd(env unstickEnv) *cobra.Command {
	var workdir, actor, root string
	cmd := &cobra.Command{
		Use:   "withdraw-orphans",
		Short: "Withdraw the open support-requests that block no open bead",
		Long: `Withdraws each id of the orphan-requests section that
` + "`pb unstick prepare`" + ` recorded in --workdir (prepare.json, also
triage-orphan-requests.txt) by running, once per id,

  support-request withdraw --request <id> --responder agent --bd-dir <root> --actor <actor>

The tracker root is resolved as ` + "`pb unstick prepare`" + ` resolves it: --root,
else $PN_WORKSPACE_ROOT, else the nearest pn-workspace.toml. The orphans are
not computed again.

The first stdout line is
  outcome=withdrawn count=<n> refused=<csv> failed=<csv>
or, when the helper is not on PATH (nothing is run),
  outcome=skipped reason=no-helper
A helper refusal (reason=blocks-open-bead: the export was stale and the request
blocks an open bead after all) is listed under refused and the request is left.
Any other failure of a helper call is listed under failed.

Exit codes: 0 ok (including refused and skipped); 1 IO or internal error;
2 usage error; 3 at least one helper call failed.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			w, err := requireWorkdir(workdir)
			if err != nil {
				return err
			}
			if actor == "" {
				return usageErrorf("--actor is required")
			}
			r, err := resolveRoot(env, root)
			if err != nil {
				return err
			}
			st, err := unstick.ReadPrepare(w.Join(unstick.PrepareFile))
			if err != nil {
				return fmt.Errorf("%w (run `pb unstick prepare` first)", err)
			}
			out := cmd.OutOrStdout()
			if env.lookPath(supportRequestHelper) != nil {
				_, err := fmt.Fprintln(out, "outcome=skipped reason=no-helper")
				return err
			}
			var refused, failed []string
			count := 0
			for _, id := range st.OrphanRequests {
				switch withdrawOne(cmd, env, r, actor, id) {
				case withdrawDone:
					count++
				case withdrawRefused:
					refused = append(refused, id)
				default:
					failed = append(failed, id)
				}
			}
			if _, err := fmt.Fprintf(out, "outcome=withdrawn count=%d refused=%s failed=%s\n",
				count, strings.Join(refused, ","), strings.Join(failed, ",")); err != nil {
				return err
			}
			if len(failed) > 0 {
				return bdFailure(fmt.Errorf("support-request withdraw failed for %s", strings.Join(failed, ",")))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&workdir, "workdir", "", "absolute path of the sweep work directory written by prepare (required)")
	cmd.Flags().StringVar(&actor, "actor", "", "actor id the helper records on each withdrawal (required)")
	cmd.Flags().StringVar(&root, "root", "", "pn workspace root holding the beads DB (default: $PN_WORKSPACE_ROOT, else the nearest pn-workspace.toml)")
	return cmd
}

type withdrawResult int

const (
	withdrawDone withdrawResult = iota
	withdrawRefused
	withdrawFailed
)

// withdrawOne runs the helper for one request and classifies its answer by the
// first stdout line (outcome=...), which the helper prints before any non-zero
// exit.
func withdrawOne(cmd *cobra.Command, env unstickEnv, root, actor, id string) withdrawResult {
	res, err := env.Runner.Run(cmdCtx(cmd), supportRequestHelper, []string{
		"withdraw", "--request", id, "--responder", "agent", "--bd-dir", root, "--actor", actor,
	}, run.Options{})
	first, _, _ := strings.Cut(res.Stdout, "\n")
	outcome := ""
	for _, f := range strings.Fields(first) {
		if v, ok := strings.CutPrefix(f, "outcome="); ok {
			outcome = v
		}
	}
	switch {
	case outcome == "refused":
		return withdrawRefused
	case err != nil || outcome != "withdrawn":
		return withdrawFailed
	}
	return withdrawDone
}
