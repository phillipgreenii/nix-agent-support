// Package fold decides which responses wait to be folded into the bead a
// request blocks, and reads the bead's folded_requests record.
package fold

import (
	"encoding/json"
	"slices"
)

// Closed is one blocker of a bead as the fold rule reads it.
type Closed struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Status     string `json:"status"`
	Resolution string `json:"resolution"`
}

// RequestType is the bead type of a support request.
const RequestType = "support-request"

// Withdrawn is the resolution of a request nobody answered.
const Withdrawn = "withdrawn"

// Waits reports whether one blocker's response waits to be folded: a closed
// support-request whose resolution is not withdrawn (an absent resolution
// counts, read as answered) and that is not already folded.
func Waits(b Closed, folded []string) bool {
	return b.Type == RequestType && b.Status == "closed" &&
		b.Resolution != Withdrawn && !slices.Contains(folded, b.ID)
}

// Pending returns the ids of the blockers whose response waits to be folded, in
// input order. A folded id that is not a blocker is ignored.
func Pending(blockers []Closed, folded []string) []string {
	out := []string{}
	for _, b := range blockers {
		if Waits(b, folded) {
			out = append(out, b.ID)
		}
	}
	return out
}

// Parse reads a stored folded_requests value. bd stores the key either as a
// JSON array or as a string that holds a JSON array text; both are accepted. An
// absent, empty or unreadable value is the empty list.
func Parse(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var ids []string
	if json.Unmarshal(raw, &ids) == nil {
		return ids
	}
	var text string
	if json.Unmarshal(raw, &text) == nil && text != "" {
		if json.Unmarshal([]byte(text), &ids) == nil {
			return ids
		}
	}
	return nil
}

// Text renders ids as the JSON array text that is written to folded_requests.
func Text(ids []string) string {
	if ids == nil {
		ids = []string{}
	}
	b, _ := json.Marshal(ids)
	return string(b)
}
