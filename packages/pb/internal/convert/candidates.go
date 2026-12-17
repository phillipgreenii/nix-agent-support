// Package convert holds the deterministic stages of the /pb:convert-stops
// command: which open beads are candidates for conversion, how they are
// batched, and how the per-bead results the batch workers wrote are assembled
// into the session report. The per-bead judgement stays with the workers.
package convert

import (
	"os"
	"slices"
	"strings"

	"github.com/phillipgreenii/pb/internal/unstick"
)

// Labels that make an open bead a candidate.
const (
	LabelHuman     = "human"
	LabelEscalated = "escalated"
)

// Row types and the metadata that mark a request as coming from the conversion.
const (
	TypeSupportRequest = "support-request"
	MetaFiledBy        = "filed_by"
	FiledByConversion  = "conversion"
)

// Candidate is one open bead that carries a stop label.
type Candidate struct {
	ID     string   `json:"id"`
	Title  string   `json:"title,omitempty"`
	Type   string   `json:"type"`
	Status string   `json:"status"`
	Labels []string `json:"labels"`
	// Converted reports whether a blocker of the bead already carries
	// filed_by=conversion; ConvertedRequests lists those blockers.
	Converted         bool     `json:"converted"`
	ConvertedRequests []string `json:"converted_requests"`
}

// Candidates returns every bead of rows whose status is not closed, whose type
// is not support-request and that carries human or escalated, in id order.
func Candidates(rows []unstick.Row) []Candidate {
	g := unstick.NewGraph(rows)
	var out []Candidate
	for _, id := range g.IDs() {
		r, _ := g.Row(id)
		if r.Status == unstick.StatusClosed || r.IssueType == TypeSupportRequest {
			continue
		}
		if !r.HasLabel(LabelHuman) && !r.HasLabel(LabelEscalated) {
			continue
		}
		c := Candidate{
			ID: r.ID, Title: r.Title, Type: r.IssueType, Status: r.Status,
			Labels: append([]string{}, r.Labels...), ConvertedRequests: []string{},
		}
		for _, b := range g.Blockers(id) {
			br, ok := g.Row(b)
			if !ok || br.IssueType != TypeSupportRequest {
				continue
			}
			if v, _ := br.Metadata[MetaFiledBy].(string); v == FiledByConversion {
				c.ConvertedRequests = append(c.ConvertedRequests, b)
			}
		}
		c.Converted = len(c.ConvertedRequests) > 0
		out = append(out, c)
	}
	return out
}

// Batches splits cands into batches of at most size candidates, in order.
// size below 1 is treated as 1.
func Batches(cands []Candidate, size int) [][]Candidate {
	if size < 1 {
		size = 1
	}
	var out [][]Candidate
	for chunk := range slices.Chunk(cands, size) {
		out = append(out, chunk)
	}
	return out
}

// ChildEnv returns environ without BEADS_DIR when tracker is non-empty, so an
// inherited BEADS_DIR cannot override the explicit tracker root; with no
// tracker the environment is returned unchanged.
func ChildEnv(environ []string, tracker string) []string {
	if tracker == "" {
		return environ
	}
	out := make([]string, 0, len(environ))
	for _, kv := range environ {
		if strings.HasPrefix(kv, "BEADS_DIR=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// ProcessEnv is the current process environment (a variable so tests can pin it).
var ProcessEnv = os.Environ
