package main

import (
	"fmt"
	"time"

	"github.com/phillipgreenii/pb/internal/convert"
	"github.com/phillipgreenii/pb/internal/run"
	"github.com/phillipgreenii/pb/internal/unstick"
	"github.com/spf13/cobra"
)

const defaultConvertBatchSize = 10

func newConvertStopsCmd() *cobra.Command {
	return newConvertStopsCmdWith(defaultUnstickEnv())
}

func newConvertStopsCmdWith(env unstickEnv) *cobra.Command {
	cmd := &cobra.Command{
		Use:          "convert-stops",
		Short:        "Deterministic stages of the one-time /pb:convert-stops conversion",
		SilenceUsage: true,
		Long: `Deterministic stages of the /pb:convert-stops conversion of existing labeled
work beads: prepare lists the candidates and writes one file per batch, report
assembles the per-bead results the batch workers wrote. Per-bead judgement stays
with the pb:convert-batch-worker subagents.

Exit codes: 0 ok; 1 IO or internal error; 2 usage error; 3 a bd call failed.`,
	}
	cmd.AddCommand(newConvertPrepareCmd(env))
	cmd.AddCommand(newConvertReportCmd())
	return cmd
}

func newConvertPrepareCmd(env unstickEnv) *cobra.Command {
	var workdir, dir string
	var batchSize int
	cmd := &cobra.Command{
		Use:   "prepare",
		Short: "List the open beads that carry human or escalated and write one file per batch",
		Long: `Exports the bead database of the tracker at --dir (plain bd when --dir is
absent; with --dir given BEADS_DIR is removed from bd's environment), then writes
<workdir>/batches/B<NN>.json, one file per batch of --batch-size beads (default
10), and <workdir>/prepare.json. A candidate is a bead whose status is not
closed, whose type is not support-request and that carries human or escalated;
each is listed with its type, labels and whether a blocker with
filed_by=conversion already exists. --workdir MUST be an existing directory.

First line: outcome=prepared batches=<n> beads=<n>.

Exit codes: 0 ok; 1 IO or internal error; 2 usage error; 3 a bd call failed.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			w, err := requireWorkdir(workdir)
			if err != nil {
				return err
			}
			if batchSize < 1 {
				return usageErrorf("--batch-size must be at least 1, got %d", batchSize)
			}
			export := w.Join(convert.ExportFile)
			args := []string{"export", "-o", export}
			if dir != "" {
				args = append([]string{"-C", dir}, args...)
			}
			opts := run.Options{Env: convert.ChildEnv(convert.ProcessEnv(), dir), Timeout: 5 * time.Minute}
			if res, rerr := env.Runner.Run(cmdCtx(cmd), "bd", args, opts); rerr != nil {
				return bdFailure(fmt.Errorf("bd export: %w [bd: %s]", rerr, run.Detail("bd", res)))
			}
			rows, err := unstick.ReadExportFile(export)
			if err != nil {
				return err
			}
			cands := convert.Candidates(rows)
			prep, err := convert.WriteBatches(w.Path, convert.Batches(cands, batchSize))
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "outcome=prepared batches=%d beads=%d\n", len(prep.Batches), len(cands))
			if len(prep.Batches) > 0 {
				fmt.Fprintln(out)
			}
			for _, b := range prep.Batches {
				fmt.Fprintf(out, "%s %d %s\n", b.Name, len(b.IDs), b.File)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&workdir, "workdir", "", "absolute path of an existing work directory (required)")
	cmd.Flags().StringVar(&dir, "dir", "", "tracker root handed to bd -C (default: plain bd)")
	cmd.Flags().IntVar(&batchSize, "batch-size", defaultConvertBatchSize, "beads per batch")
	return cmd
}

func newConvertReportCmd() *cobra.Command {
	var workdir string
	cmd := &cobra.Command{
		Use:   "report",
		Short: "Assemble the per-bead results the batch workers wrote",
		Long: `Reads <workdir>/prepare.json and <workdir>/results/*.json and prints the first
line outcome=reported leave=<n> fold-in=<n> convert=<n> cannot-tell=<n>, a
blank line, then one entry per bead with its id, its outcome and, for convert,
each request the worker filed or proposes. A result file that cannot be read
counts as cannot-tell.

Exit codes: 0 ok; 1 IO or internal error (including a missing prepare.json);
2 usage error.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			w, err := requireWorkdir(workdir)
			if err != nil {
				return err
			}
			prep, err := convert.ReadPrepared(w.Path)
			if err != nil {
				return fmt.Errorf("%w (run `pb convert-stops prepare` first)", err)
			}
			rep, err := convert.BuildReport(w.Path, prep)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintln(out, rep.FirstLine())
			fmt.Fprintln(out)
			_, err = fmt.Fprint(out, rep.Render())
			return err
		},
	}
	cmd.Flags().StringVar(&workdir, "workdir", "", "absolute path of the work directory (required)")
	return cmd
}
