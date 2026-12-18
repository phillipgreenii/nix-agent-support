package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/phillipgreenii/pb/internal/claims"
	"github.com/phillipgreenii/pb/internal/run"
	"github.com/spf13/cobra"
)

func newClaimsCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "claims", Short: "Claim hygiene helpers"}
	cmd.AddCommand(newClaimsReclaimDormantCmd())
	return cmd
}

func newClaimsReclaimDormantCmd() *cobra.Command {
	var (
		dir, actor, sessionsDir, projectsDir string
		threshold                            time.Duration
		dryRun, asJSON                       bool
	)
	cmd := &cobra.Command{
		Use:   "reclaim-dormant",
		Short: "Release in_progress claims of <uuid>-drain / <uuid>-unblock actors whose session is gone and idle",
		Long: `Lists the in_progress beads and considers ONLY those whose assignee is
<session-uuid>-drain or <session-uuid>-unblock (the shapes "pb actor" produces).
Any other assignee (a person, a pg-router pool actor, -unstick, -handoff) is
never touched.

For each such claim:
  1. LIVE: a --sessions-dir/*.json record whose sessionId is the uuid and whose
     pid is running with a start time equal to the record's procStart (a reused
     pid counts as dead): skipped.
  2. FRESH: no live process but the transcript (--projects-dir/*/<uuid>.jsonl)
     was modified within --threshold (default 6h): skipped.
  3. Otherwise: one bd comment ("session <uuid> has no live process; transcript
     idle since <t>; dormant, may resume"), then ONE bd update --status open
     --assignee "" guarded by --if-assignee. Labels, priority, worktree and
     branch are untouched. A transcript that cannot be found counts as idle.

Run it at the start of each /drain-beads and /unblock-human-beads claim cycle
and in the /unstick-beads sweep. --dry-run changes nothing.

Output: one line per considered claim,
  <outcome> bead=<id> session=<uuid> assignee=<actor> [idle-since=<t>]
with outcome released | would-release | skipped-live | skipped-fresh |
skipped-changed, then a final line
  summary released=<n> would-release=<n> skipped=<n>
Exit codes: 0 ok; 1 failure (bd or IO); 2 usage error.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(actor) == "" {
				return usageErrorf("--actor must not be empty")
			}
			if dir != "" && !filepath.IsAbs(dir) {
				return usageErrorf("--dir must be an absolute path, got %q", dir)
			}
			if threshold <= 0 {
				return usageErrorf("--threshold must be positive, got %s", threshold)
			}
			home, _ := os.UserHomeDir()
			if sessionsDir == "" {
				sessionsDir = filepath.Join(home, ".claude", "sessions")
			}
			if projectsDir == "" {
				projectsDir = filepath.Join(home, ".claude", "projects")
			}
			rows, err := claims.ReclaimDormant(cmd.Context(), run.CLIRunner{}, claims.Params{
				Dir: dir, Actor: actor, SessionsDir: sessionsDir, ProjectsDir: projectsDir,
				Threshold: threshold, Now: nowUTC(), DryRun: dryRun,
			})
			out := cmd.OutOrStdout()
			if asJSON {
				_ = json.NewEncoder(out).Encode(rows)
			} else {
				rel, would, skipped := 0, 0, 0
				for _, r := range rows {
					fmt.Fprintf(out, "%s bead=%s session=%s assignee=%s", r.Outcome, r.Bead, r.Session, r.Assignee)
					if r.Idle != "" {
						fmt.Fprintf(out, " idle-since=%s", r.Idle)
					}
					fmt.Fprintln(out)
					switch r.Outcome {
					case claims.OutcomeReleased:
						rel++
					case claims.OutcomeWouldFree:
						would++
					default:
						skipped++
					}
				}
				fmt.Fprintf(out, "summary released=%d would-release=%d skipped=%d\n", rel, would, skipped)
			}
			return err
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "beads tracker root for bd -C (default: bd's own resolution)")
	cmd.Flags().StringVar(&actor, "actor", "", "actor id for the bd comment and update (required)")
	cmd.Flags().StringVar(&sessionsDir, "sessions-dir", "", "session records directory (default ~/.claude/sessions)")
	cmd.Flags().StringVar(&projectsDir, "projects-dir", "", "transcripts directory (default ~/.claude/projects)")
	cmd.Flags().DurationVar(&threshold, "threshold", claims.DefaultThreshold, "transcript idle time needed to release")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "report what would be released; change nothing")
	cmd.Flags().BoolVar(&asJSON, "json", false, "JSON output")
	_ = cmd.MarkFlagRequired("actor")
	return cmd
}
