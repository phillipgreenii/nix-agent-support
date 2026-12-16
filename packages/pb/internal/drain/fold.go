package drain

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/phillipgreenii/pb/internal/run"
)

// FoldUnknown is the fold value when a bd call behind the count failed.
const FoldUnknown = "unknown"

const (
	// blockerTypeKey is the key that carries a blocker's type in each record of
	// `bd dep list <id> --type blocks --json`. The support-request helper
	// records the same fact (internal/tracker/bdfacts.go); this decoder copies
	// it rather than importing that module.
	blockerTypeKey      = "issue_type"
	supportRequestType  = "support-request"
	withdrawnResolution = "withdrawn"
)

// PendingFolds counts the responses that wait to be folded into bead beadID. A
// response waits when its request is a blocks blocker of the bead, has type
// support-request, is closed, has a resolution other than withdrawn (an absent
// resolution counts, read as answered) and is not in the bead's
// folded_requests. dir is the tracker directory the verb carries. It costs one
// `bd dep list <id> --type blocks --json` and, only when a closed
// support-request is among the blockers, one `bd show <ids> --json`.
func PendingFolds(ctx context.Context, d Deps, dir, beadID string, metadata map[string]json.RawMessage) (int, error) {
	return pendingFolds(ctx, d.runner(), dir, beadID, metadata)
}

func pendingFolds(ctx context.Context, r run.Runner, dir, beadID string, metadata map[string]json.RawMessage) (int, error) {
	opts := run.Options{Env: append(os.Environ(), "BD_JSON_ENVELOPE=1")}
	args := append(foldDirArgs(dir), "dep", "list", beadID, "--type", "blocks", "--json")
	res, err := r.Run(ctx, "bd", args, opts)
	if err != nil {
		return 0, fmt.Errorf("bd dep list %s: %w", beadID, err)
	}
	var blockers []map[string]json.RawMessage
	if err := decodeRows(res.Stdout, &blockers); err != nil {
		return 0, fmt.Errorf("bd dep list %s: %w", beadID, err)
	}
	folded := foldedIDs(metadata["folded_requests"])
	var ids []string
	for _, b := range blockers {
		id, typ, status := rawString(b["id"]), rawString(b[blockerTypeKey]), rawString(b["status"])
		if typ == supportRequestType && status == "closed" && !slices.Contains(folded, id) && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return 0, nil
	}
	showArgs := append(append(foldDirArgs(dir), "show"), ids...)
	res, err = r.Run(ctx, "bd", append(showArgs, "--json"), opts)
	if err != nil {
		return 0, fmt.Errorf("bd show %s: %w", strings.Join(ids, " "), err)
	}
	var shown []struct {
		ID       string                     `json:"id"`
		Metadata map[string]json.RawMessage `json:"metadata"`
	}
	if err := decodeRows(res.Stdout, &shown); err != nil {
		return 0, fmt.Errorf("bd show %s: %w", strings.Join(ids, " "), err)
	}
	resolution := map[string]string{}
	for _, s := range shown {
		resolution[s.ID] = rawString(s.Metadata["resolution"])
	}
	n := 0
	for _, id := range ids {
		if resolution[id] != withdrawnResolution {
			n++
		}
	}
	return n, nil
}

// foldCount renders the fold pair value for a verb: the count, or FoldUnknown
// when a bd call behind it failed.
func foldCount(ctx context.Context, r run.Runner, dir, beadID string, metadata map[string]json.RawMessage) string {
	n, err := pendingFolds(ctx, r, dir, beadID, metadata)
	if err != nil {
		return FoldUnknown
	}
	return strconv.Itoa(n)
}

func foldDirArgs(dir string) []string {
	if dir == "" {
		return nil
	}
	return []string{"-C", dir}
}

// decodeRows decodes a bd --json answer into a slice, accepting the bare array,
// the {"data": ...} envelope and a single object.
func decodeRows[T any](out string, dst *[]T) error {
	data := strings.TrimSpace(out)
	var env map[string]json.RawMessage
	if json.Unmarshal([]byte(data), &env) == nil {
		if d, ok := env["data"]; ok {
			data = strings.TrimSpace(string(d))
		}
	}
	switch {
	case data == "" || data == "null":
		return nil
	case strings.HasPrefix(data, "["):
		return json.Unmarshal([]byte(data), dst)
	case strings.HasPrefix(data, "{"):
		var one T
		if err := json.Unmarshal([]byte(data), &one); err != nil {
			return err
		}
		*dst = []T{one}
		return nil
	}
	return fmt.Errorf("unexpected bd answer %.80q", data)
}

func rawString(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

// foldedIDs reads a stored folded_requests value: a JSON array of ids, or a
// string that holds a JSON array. Anything else is the empty list.
func foldedIDs(raw json.RawMessage) []string {
	var ids []string
	if json.Unmarshal(raw, &ids) == nil {
		return ids
	}
	var text string
	if json.Unmarshal(raw, &text) == nil && json.Unmarshal([]byte(text), &ids) == nil {
		return ids
	}
	return nil
}
