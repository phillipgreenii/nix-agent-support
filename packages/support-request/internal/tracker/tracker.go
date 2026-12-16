// Package tracker is the helper's client over the machine's bd. It decodes the
// bare-array and the {"data": ...} envelopes of bd --json alike, starts every
// call as `bd -C <dir>` when a tracker root is set (with BEADS_DIR removed from
// the child's environment, so an inherited tracker cannot win over the flag),
// and passes --limit 0 on every list query.
package tracker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/phillipgreenii/x/cmdrun"
)

// CallTimeout bounds each bd call.
const CallTimeout = 2 * time.Minute

// precondition is bd's exit code for a failed --if-assignee guard.
const precondition = 13

// ErrNotFound marks a bd answer that the tracker does not hold an id.
var ErrNotFound = errors.New("not found in the tracker")

// ErrPrecondition marks a bd update whose --if-assignee guard did not match;
// nothing was written.
var ErrPrecondition = errors.New("bd update guard mismatch (--if-assignee)")

// Error is a failed bd call.
type Error struct {
	Op   string
	Code int
	Out  string
}

func (e *Error) Error() string {
	return fmt.Sprintf("%s: bd exited %d: %s", e.Op, e.Code, e.Out)
}

// Issue is the part of a bead the helper reads.
type Issue struct {
	ID          string                     `json:"id"`
	Type        string                     `json:"issue_type"`
	Status      string                     `json:"status"`
	Title       string                     `json:"title"`
	Description string                     `json:"description"`
	Assignee    string                     `json:"assignee"`
	Priority    int                        `json:"priority"`
	Labels      []string                   `json:"labels"`
	Metadata    map[string]json.RawMessage `json:"metadata"`
	CloseReason string                     `json:"close_reason"`
	DeferUntil  *time.Time                 `json:"defer_until"`
}

// Blocker is one end of a blocks edge as `bd dep list --json` reports it.
type Blocker struct {
	ID     string   `json:"id"`
	Type   string   `json:"issue_type"`
	Status string   `json:"status"`
	Labels []string `json:"labels"`
}

// MetaString reads a metadata value that is a JSON string; ok is false when the
// key is absent or holds anything else.
func (i Issue) MetaString(key string) (string, bool) {
	raw, ok := i.Metadata[key]
	if !ok {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

// Client runs bd. Run nil means cmdrun.Exec. Dir empty means plain bd; Dir set
// means bd -C Dir on every call. Actor is passed as --actor on every write.
type Client struct {
	Run   cmdrun.Runner
	Dir   string
	Actor string
}

func (c Client) runner() cmdrun.Runner {
	if c.Run == nil {
		return cmdrun.Exec
	}
	return c.Run
}

// childEnv is the parent environment without BEADS_DIR.
func childEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "BEADS_DIR=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func (c Client) exec(ctx context.Context, op string, stdin []byte, args ...string) (string, error) {
	if c.Dir != "" {
		args = append([]string{"-C", c.Dir}, args...)
	}
	res := c.runner()(ctx, cmdrun.Call{
		Name: "bd", Args: args, Stdin: stdin,
		Env: childEnv(), EnvMode: cmdrun.EnvExact, Timeout: CallTimeout,
	})
	if !res.OK() {
		out := strings.TrimSpace(string(res.Stdout) + "\n" + string(res.Stderr))
		if res.StartErr != nil {
			out = res.StartErr.Error()
		}
		e := &Error{Op: op, Code: res.Code, Out: out}
		if res.Code == precondition {
			return "", fmt.Errorf("%s: %w", op, ErrPrecondition)
		}
		if looksNotFound(out) {
			return "", fmt.Errorf("%s: %w: %w", op, ErrNotFound, e)
		}
		return "", e
	}
	return string(res.Stdout), nil
}

func looksNotFound(out string) bool {
	l := strings.ToLower(out)
	return strings.Contains(l, "no issue found") || strings.Contains(l, "no issues found") ||
		strings.Contains(l, "not found")
}

// Unwrap returns the payload of a bd --json answer: the "data" member of an
// object that has one, otherwise the whole answer.
func Unwrap(out []byte) json.RawMessage {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(out, &probe); err == nil {
		if d, ok := probe["data"]; ok {
			return d
		}
	}
	return json.RawMessage(out)
}

// DecodeList decodes a bd --json answer into a slice, accepting the bare array,
// the {"data": [...]} envelope and a single object (bare or under "data").
func DecodeList[T any](out []byte) ([]T, error) {
	data := strings.TrimSpace(string(Unwrap(out)))
	switch {
	case data == "" || data == "null":
		return nil, nil
	case strings.HasPrefix(data, "["):
		var many []T
		if err := json.Unmarshal([]byte(data), &many); err != nil {
			return nil, fmt.Errorf("decode bd json: %w", err)
		}
		return many, nil
	case strings.HasPrefix(data, "{"):
		var one T
		if err := json.Unmarshal([]byte(data), &one); err != nil {
			return nil, fmt.Errorf("decode bd json: %w", err)
		}
		return []T{one}, nil
	}
	return nil, fmt.Errorf("decode bd json: unexpected answer %.80q", data)
}

// Show reads the beads with the given ids (one bd show call).
func (c Client) Show(ctx context.Context, ids ...string) ([]Issue, error) {
	args := append([]string{"show"}, ids...)
	args = append(args, "--json")
	out, err := c.exec(ctx, "bd show "+strings.Join(ids, " "), nil, args...)
	if err != nil {
		return nil, err
	}
	issues, err := DecodeList[Issue]([]byte(out))
	if err != nil {
		return nil, err
	}
	if len(issues) == 0 {
		return nil, fmt.Errorf("bd show %s: %w", strings.Join(ids, " "), ErrNotFound)
	}
	return issues, nil
}

// ShowOne reads one bead.
func (c Client) ShowOne(ctx context.Context, id string) (Issue, error) {
	issues, err := c.Show(ctx, id)
	if err != nil {
		return Issue{}, err
	}
	return issues[0], nil
}

// Blockers lists what id depends on through blocks edges
// (bd dep list <id> --type blocks --json). A record without a type is read with
// one bd show.
func (c Client) Blockers(ctx context.Context, id string) ([]Blocker, error) {
	return c.depList(ctx, id, false)
}

// Dependents lists what depends on id through blocks edges (adds
// --direction=up).
func (c Client) Dependents(ctx context.Context, id string) ([]Blocker, error) {
	return c.depList(ctx, id, true)
}

func (c Client) depList(ctx context.Context, id string, up bool) ([]Blocker, error) {
	args := []string{"dep", "list", id, "--type", "blocks"}
	if up {
		args = append(args, "--direction=up")
	}
	args = append(args, "--json")
	out, err := c.exec(ctx, "bd dep list "+id, nil, args...)
	if err != nil {
		return nil, err
	}
	rows, err := DecodeList[Blocker]([]byte(out))
	if err != nil {
		return nil, err
	}
	for i := range rows {
		if rows[i].Type != "" {
			continue
		}
		iss, err := c.ShowOne(ctx, rows[i].ID)
		if err != nil {
			return nil, err
		}
		rows[i].Type = iss.Type
		if rows[i].Status == "" {
			rows[i].Status = iss.Status
		}
		if rows[i].Labels == nil {
			rows[i].Labels = iss.Labels
		}
	}
	return rows, nil
}

// List runs bd list with --limit 0 and the extra flags, so no row is capped.
func (c Client) List(ctx context.Context, extra ...string) ([]Issue, error) {
	args := append([]string{"list", "--limit", "0", "--json"}, extra...)
	out, err := c.exec(ctx, "bd list", nil, args...)
	if err != nil {
		return nil, err
	}
	return DecodeList[Issue]([]byte(out))
}

// Ready runs bd ready with --limit 0 and the extra flags.
func (c Client) Ready(ctx context.Context, extra ...string) ([]Issue, error) {
	args := append([]string{"ready", "--limit", "0", "--json"}, extra...)
	out, err := c.exec(ctx, "bd ready", nil, args...)
	if err != nil {
		return nil, err
	}
	return DecodeList[Issue]([]byte(out))
}

// TypeRegistered reports whether bd types --json lists name among the core,
// custom or system types.
func (c Client) TypeRegistered(ctx context.Context, name string) (bool, error) {
	out, err := c.exec(ctx, "bd types", nil, "types", "--json")
	if err != nil {
		return false, err
	}
	var groups map[string]json.RawMessage
	if err := json.Unmarshal(Unwrap([]byte(out)), &groups); err != nil {
		return false, fmt.Errorf("decode bd types json: %w", err)
	}
	for _, group := range groups {
		// The real bd also reports "schema_version": 1 beside the type lists;
		// only an array is a list of types.
		var entries []json.RawMessage
		if json.Unmarshal(group, &entries) != nil {
			continue
		}
		for _, raw := range entries {
			var s string
			if json.Unmarshal(raw, &s) == nil && s == name {
				return true, nil
			}
			var o struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(raw, &o) == nil && o.Name == name {
				return true, nil
			}
		}
	}
	return false, nil
}

// CreateArgs is one bd create of a bead that blocks another.
type CreateArgs struct {
	Type         string
	Title        string
	BodyFile     string
	Priority     int
	Blocks       string
	MetadataJSON string
	Labels       []string
}

// Create runs ONE bd create, joining the new bead to Blocks by a blocks edge
// (--deps blocks:<id>), and returns the new id.
func (c Client) Create(ctx context.Context, a CreateArgs) (string, error) {
	args := []string{
		"create", "--type", a.Type, "--title", a.Title, "--body-file", a.BodyFile,
		"--priority", strconv.Itoa(a.Priority), "--deps", "blocks:" + a.Blocks,
		"--metadata", a.MetadataJSON,
	}
	if len(a.Labels) > 0 {
		args = append(args, "--labels", strings.Join(a.Labels, ","))
	}
	args = append(args, "--actor", c.Actor, "--silent")
	out, err := c.exec(ctx, "bd create", nil, args...)
	if err != nil {
		return "", err
	}
	lines := strings.Fields(strings.TrimSpace(out))
	if len(lines) == 0 {
		return "", &Error{Op: "bd create", Out: "no id printed"}
	}
	return lines[len(lines)-1], nil
}

// UpdateArgs is one bd update call.
type UpdateArgs struct {
	Status        string
	ClearAssignee bool
	// IfAssignee, when non-nil, adds --if-assignee <value> (empty requires an
	// unassigned bead).
	IfAssignee  *string
	SetMetadata [][2]string
	// AddLabels and RemoveLabels add one --add-label or --remove-label each.
	AddLabels    []string
	RemoveLabels []string
	// BodyFile, when set, replaces the description with the file's text.
	BodyFile string
	// Defer, when set, hides the bead until that RFC 3339 time (--defer).
	Defer string
	// Priority, when non-nil, sets the priority (--priority).
	Priority *int
	// Title, when set, replaces the title (--title).
	Title string
}

// Update runs ONE bd update of id. A guard mismatch is ErrPrecondition.
func (c Client) Update(ctx context.Context, id string, a UpdateArgs) error {
	args := []string{"update", id}
	if a.Status != "" {
		args = append(args, "--status", a.Status)
	}
	if a.ClearAssignee {
		args = append(args, "--assignee", "")
	}
	if a.IfAssignee != nil {
		args = append(args, "--if-assignee", *a.IfAssignee)
	}
	for _, kv := range a.SetMetadata {
		args = append(args, "--set-metadata", kv[0]+"="+kv[1])
	}
	for _, l := range a.AddLabels {
		args = append(args, "--add-label", l)
	}
	for _, l := range a.RemoveLabels {
		args = append(args, "--remove-label", l)
	}
	if a.BodyFile != "" {
		args = append(args, "--body-file", a.BodyFile)
	}
	if a.Defer != "" {
		args = append(args, "--defer", a.Defer)
	}
	if a.Priority != nil {
		args = append(args, "--priority", strconv.Itoa(*a.Priority))
	}
	if a.Title != "" {
		args = append(args, "--title", a.Title)
	}
	args = append(args, "--actor", c.Actor, "--json")
	_, err := c.exec(ctx, "bd update "+id, nil, args...)
	return err
}

// Close closes id; the reason travels on stdin, never on a flag.
func (c Client) Close(ctx context.Context, id, reason string) error {
	return c.CloseForce(ctx, id, reason, false)
}

// CloseForce closes id like Close and, when force is set, adds bd's --force
// flag so the close goes through while a blocker is still open.
func (c Client) CloseForce(ctx context.Context, id, reason string, force bool) error {
	args := []string{"close", id, "--reason-file", "-"}
	if force {
		args = append(args, "--force")
	}
	args = append(args, "--actor", c.Actor, "--json")
	_, err := c.exec(ctx, "bd close "+id, []byte(reason), args...)
	return err
}

// AddDependency adds the blocks edge that makes issue depend on dependsOn.
func (c Client) AddDependency(ctx context.Context, issue, dependsOn string) error {
	_, err := c.exec(ctx, "bd dep add "+issue+" "+dependsOn, nil,
		"dep", "add", issue, dependsOn, "--actor", c.Actor)
	return err
}

// RemoveDependency removes the edge that makes issue depend on dependsOn.
func (c Client) RemoveDependency(ctx context.Context, issue, dependsOn string) error {
	_, err := c.exec(ctx, "bd dep remove "+issue+" "+dependsOn, nil,
		"dep", "remove", issue, dependsOn, "--actor", c.Actor)
	return err
}
