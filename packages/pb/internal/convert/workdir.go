package convert

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Names inside a conversion work directory.
const (
	BatchesDir  = "batches"
	ResultsDir  = "results"
	PrepareFile = "prepare.json"
	ExportFile  = "export.jsonl"
)

// BatchName is the name of the n-th batch, counting from 1 (B01, B02, ...).
func BatchName(n int) string { return fmt.Sprintf("B%02d", n) }

// Prepared is prepare.json: what prepare wrote, which report reads back.
type Prepared struct {
	Batches []PreparedBatch `json:"batches"`
}

// PreparedBatch names one batch file and the ids it lists.
type PreparedBatch struct {
	Name string   `json:"name"`
	File string   `json:"file"`
	IDs  []string `json:"ids"`
}

// WriteBatches writes batches/B<NN>.json (a JSON array of candidates) and
// prepare.json under workdir, and creates results/ when missing.
func WriteBatches(workdir string, batches [][]Candidate) (Prepared, error) {
	p := Prepared{Batches: []PreparedBatch{}}
	for _, d := range []string{BatchesDir, ResultsDir} {
		if err := os.MkdirAll(filepath.Join(workdir, d), 0o700); err != nil {
			return p, err
		}
	}
	for i, b := range batches {
		name := BatchName(i + 1)
		file := filepath.Join(workdir, BatchesDir, name+".json")
		if err := writeJSONFile(file, b); err != nil {
			return p, err
		}
		pb := PreparedBatch{Name: name, File: file, IDs: []string{}}
		for _, c := range b {
			pb.IDs = append(pb.IDs, c.ID)
		}
		p.Batches = append(p.Batches, pb)
	}
	return p, writeJSONFile(filepath.Join(workdir, PrepareFile), p)
}

// ReadPrepared reads prepare.json from workdir.
func ReadPrepared(workdir string) (Prepared, error) {
	var p Prepared
	b, err := os.ReadFile(filepath.Join(workdir, PrepareFile))
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return p, fmt.Errorf("%s: %w", PrepareFile, err)
	}
	return p, nil
}

func writeJSONFile(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o600)
}

// ResultFile is the path of the result file a worker writes for bead id.
func ResultFile(workdir, id string) string {
	return filepath.Join(workdir, ResultsDir, strings.ReplaceAll(id, "/", "_")+".json")
}
