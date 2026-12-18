package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/phillipgreenii/x/exitcode"
	"github.com/spf13/cobra"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/pkg/deskapi"
)

// matter export (docs/behavior/pg-desk/matter.md, "Export and import"):
// every matter, open and closed, as JSON lines (a header, then one
// {id, version, facts} line per matter, sorted by id). Export reads the store
// read-only and takes no matter lock; its one write is the meta key
// matter.last_export_at, recorded after the file is complete with the time
// taken BEFORE the read, so a matter written while the export runs counts as
// changed since (INV-MATTER-44).

// matterExportBeforeRead runs after export has taken its time and before it
// reads the matters; tests inject a write there.
var matterExportBeforeRead = func(context.Context) {}

// matterExportStamp records the export time in matter.last_export_at. The
// default opens the EXISTING store for writing without creating it
// (deskStoreOpenExisting): export's read handle is read-only, a store moved
// aside after the read must not be recreated empty, and on a read-only or
// missing store the open or the write fails, which export reports without
// failing. Tests replace it.
var matterExportStamp = func(ctx context.Context, at string) error {
	st, err := deskStoreOpenExisting()
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	return st.SetMatterExportedAt(ctx, at)
}

// matterExportStampFailed is the one stderr line of an export whose time
// could not be recorded.
const matterExportStampFailed = "export written; could not record its time: "

func newMatterExportCmd() *cobra.Command {
	var output string
	c := &cobra.Command{
		Use:   "export [--output FILE]",
		Short: "Write every matter as JSON lines, to carry them into another store",
		Long: matterUsageText(
			`Write every matter, open and closed, to FILE (or standard output): a header line`,
			`{"contract":"pg-desk.matter-export/v1","verb":"export","counter":<last id>}, then`,
			`one {"id","version","facts"} line per matter, sorted by id. Two exports of one`,
			`store are byte-identical. Link rows and history are not exported; import rebuilds`,
			`the rows from the facts. Export reads the store read-only, so it works on a`,
			`damaged or read-only store, and never creates one. Once the file is complete it`,
			`records the time it started in the store; when that cannot be done it still exits`,
			`0 and prints one stderr line. With --output it prints one summary line (nothing`,
			`under --json).`,
			``,
			`Export before moving the store aside, then import into the new store before`,
			`agents resume.`,
			``,
			matterExitHelp(matterExportExits, exitcode.Usage, exitcode.Unavailable, exitcode.Config),
		),
		Example: `  pg-desk matter export --output matters.jsonl
  pg-desk matter export > matters.jsonl`,
		Args: matterNoArgs("to write to a file: pg-desk matter export --output FILE"),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			cfg, err := loadMatterConfig(ctx)
			if err != nil {
				return err
			}
			st, err := openMatterReadStore(ctx)
			if err != nil {
				return err
			}
			at := matterNow()
			matterExportBeforeRead(ctx)
			data, n, err := readMatterExport(ctx, st, cfg.PrimaryRepo())
			_ = st.Close()
			if err != nil {
				return matterReadErr("export", err)
			}
			if err := writeMatterExport(cmd, output, data); err != nil {
				return err
			}
			if err := matterExportStamp(ctx, at); err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), matterOneLine(matterExportStampFailed+err.Error()))
			}
			if output != "" && !matterJSON(cmd) {
				_, err := fmt.Fprintf(cmd.OutOrStdout(), "exported %d matters to %s\n", n, output)
				return err
			}
			return nil
		},
	}
	c.Flags().StringVar(&output, "output", "", "Write the export to this file instead of standard output")
	matterLeaf(c)
	c.Flags().Lookup(matterFlagJSON).Usage = "Print the same pg-desk.matter-export/v1 JSON lines; with --output, print no summary line (also selected by PG_DESK_OUTPUT=json)"
	return c
}

// readMatterExport reads every matter of repo and the counter and encodes the
// export. The counter is read after the matters: it only rises, so it is at
// least every listed id.
func readMatterExport(ctx context.Context, st *store.Store, repo string) (data []byte, n int, err error) {
	ms, err := st.ListMatters(ctx, repo)
	if err != nil {
		return nil, 0, err
	}
	counter, err := st.MatterCounter(ctx)
	if err != nil {
		return nil, 0, err
	}
	lines := make([]deskapi.MatterExportLine, 0, len(ms))
	for _, e := range ms {
		id, err := strconv.ParseInt(e.EntityID, 10, 64)
		if err != nil {
			return nil, 0, fmt.Errorf("matter row %q: id is not a number", e.EntityID)
		}
		var facts bytes.Buffer
		if err := json.Compact(&facts, []byte(e.Facts)); err != nil {
			return nil, 0, fmt.Errorf("matter %d: stored facts are not JSON: %w", id, err)
		}
		lines = append(lines, deskapi.MatterExportLine{ID: id, Version: e.Version, Facts: facts.Bytes()})
	}
	data, err = deskapi.EncodeMatterExport(deskapi.MatterExportHeader{
		Contract: deskapi.MatterExportContract, Verb: deskapi.MatterExportVerb, Counter: counter,
	}, lines)
	return data, len(lines), err
}

// writeMatterExport writes the export to output (through a temporary file in
// its directory, renamed into place, so a failed write leaves no partial
// file; the file is owner-only, as the temporary file is), or to standard
// output. An output that cannot be written is exit 3.
func writeMatterExport(cmd *cobra.Command, output string, data []byte) error {
	unwritable := func(err error) error {
		// A failure of the temporary file names the --output path, never the
		// temporary file the operator did not give.
		var pe *os.PathError
		if output != "" && errors.As(err, &pe) {
			err = fmt.Errorf("%s: %w", output, pe.Err)
		}
		return &matterError{code: exitcode.Unavailable, msg: "matter export: write the output: " + err.Error(), remedy: "choose a writable --output path; no export time was recorded"}
	}
	if output == "" {
		if _, err := cmd.OutOrStdout().Write(data); err != nil {
			return unwritable(err)
		}
		return nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(output), "."+filepath.Base(output)+".tmp-*")
	if err != nil {
		return unwritable(err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // a no-op after the rename
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return unwritable(err)
	}
	if err := tmp.Close(); err != nil {
		return unwritable(err)
	}
	if err := os.Rename(tmp.Name(), output); err != nil {
		return unwritable(err)
	}
	return nil
}
