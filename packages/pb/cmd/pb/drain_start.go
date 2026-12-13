package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/phillipgreenii/pb/internal/drain"
	"github.com/spf13/cobra"
)

func newDrainStartCmd() *cobra.Command {
	return newDrainStartCmdWith(drain.Deps{})
}

func newDrainStartCmdWith(deps drain.Deps) *cobra.Command {
	var (
		scratchpad, detail, dir string
		prime, asJSON           bool
	)
	cmd := &cobra.Command{
		Use:   "start",
		Short: "Derive the drain actor, start the session mode and list this actor's in-progress beads to resume",
		Long: `The drain startup in one call. In order:

  1. Validate --scratchpad: an absolute path carrying the session id as a whole
     component, shaped like
     $CLAUDE_CODE_TMPDIR/claude-<uid>/<project>/<session-id>/drain. A missing
     directory is created (mkdir -p, mode 0700) once the id is present; an
     existing path must be a real directory (not a symlink). Else exit 2.
  2. Derive the actor exactly as "pb actor --role drain" does: the environment
     session id ($CLAUDE_SESSION_ID, else $CLAUDE_CODE_SESSION_ID) first, else
     the UUID in the scratchpad path; then "-drain". The id survives compaction
     because it is re-derived, never read back from the scratchpad.
  3. Best effort: session-mode start drain-beads --force [--detail <token>].
     mode=skipped (session-mode not installed) and mode=failed never fail the verb.
  4. With --prime only: run "bd prime" and print its output after the first line.
  5. List this actor's in_progress beads. An epic that has an in-progress
     descendant of this actor is a container, never implemented: it is released
     (--if-assignee guarded) and reported as released_epic=<id>.

First line: actor=<id> source=<env|scratchpad> mode=<set|skipped|failed>
resume=<id|none> [released_epic=<E>]. One "resume-bead <id> <type> P<n> <title>"
line follows per remaining bead (after a blank line).

--detail is ONE plain token (letters, digits and . , : = + -; at most 24).

Exit: 0 (including mode=failed); 2 usage (bad scratchpad or detail); 3 bd
unavailable (the resume query failed twice); 1 other failure.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			res, err := drain.Start(context.Background(), deps, drain.StartParams{
				Scratchpad: scratchpad, Detail: detail, Prime: prime, Dir: dir,
			})
			switch {
			case errors.Is(err, drain.ErrScratchpad):
				return usageErrorf("%v", err)
			case errors.Is(err, drain.ErrBDUnavailable):
				return newExitError(exitBD, err)
			case err != nil && res.Actor == "":
				return usageErrorf("%v", err)
			case err != nil:
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				return writeJSON(out, res)
			}
			fmt.Fprint(out, kvLine(
				[2]string{"actor", res.Actor}, [2]string{"source", res.Source}, [2]string{"mode", res.Mode},
				[2]string{"resume", res.Resume}, [2]string{"?released_epic", res.ReleasedEpic},
			))
			if res.Prime != "" {
				fmt.Fprint(out, "\n"+strings.TrimRight(res.Prime, "\n")+"\n")
			}
			if len(res.Beads) > 0 {
				fmt.Fprintln(out)
				for _, b := range res.Beads {
					fmt.Fprintf(out, "resume-bead %s %s P%s %s\n", b.ID, b.Type, strconv.Itoa(b.Priority), b.Title)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&scratchpad, "scratchpad", "", "the session's own directory (absolute; must carry the session id) (required)")
	cmd.Flags().StringVar(&detail, "detail", "", "one plain token for the session-mode detail, e.g. P1,db")
	cmd.Flags().BoolVar(&prime, "prime", false, "also run bd prime and print its output")
	cmd.Flags().StringVar(&dir, "dir", "", "bd -C target directory (default: bd's own resolution from the cwd)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "JSON output")
	_ = cmd.MarkFlagRequired("scratchpad")
	return cmd
}
