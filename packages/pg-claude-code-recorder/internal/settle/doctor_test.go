package settle

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/obs"
)

func TestDoctorCleanWritesResultFileAndGauges(t *testing.T) {
	e := newEnv(t, false)
	e.seed(5, time.Hour)
	res, err := e.sett.Doctor()
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Mismatches) != 0 || res.FilesChecked != 1 || res.MismatchFiles != 0 {
		t.Fatalf("%+v", res)
	}
	got, ok := LoadDoctor(e.state)
	if !ok || got.AtNS != e.clk.Now().UnixNano() {
		t.Fatalf("result file: %v %+v", ok, got)
	}
	if v, _ := e.obs.Reg.Gauge(obs.MDoctorLastRun, nil); v != float64(e.clk.Now().UnixNano())/1e9 {
		t.Fatalf("doctor_last_run_timestamp %v", v)
	}
	if v, ok := e.obs.Reg.Gauge(obs.MDoctorMismatchFiles, nil); !ok || v != 0 {
		t.Fatalf("doctor_mismatch_files %v %v", v, ok)
	}
}

func TestDoctorSeesAJournalThatDisagreesWithTheIndex(t *testing.T) {
	e := newEnv(t, false)
	e.seed(3, time.Hour)
	e.skipInv = true // the test makes the index disagree on purpose
	if err := e.st.WithWrite("", func(tx *sql.Tx) error {
		_, err := tx.ExecContext(context.Background(), `UPDATE files SET last_size=last_size+1`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	res, err := e.sett.Doctor()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range res.Mismatches {
		if m.Kind == MismatchJournal {
			found = true
			// The finding names the table and the row that differ.
			if !strings.Contains(m.Detail, "files: ") || !strings.Contains(m.Detail, "replay has ") {
				t.Fatalf("detail does not name what differs: %q", m.Detail)
			}
		}
	}
	if !found {
		t.Fatalf("no journal mismatch: %+v", res)
	}
}
