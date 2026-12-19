// Package attentionactions loads actions.json, the operator-owned registry of
// attention actions plus the match rules that attach them to attention items.
//
// The loader takes the file path as an argument and reads no environment
// variable. A file that cannot be used (missing, unreadable, malformed, or a
// schema_version this reader does not know) is reported as missing so callers
// treat it as "no registry".
package attentionactions

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
)

// SupportedSchemaVersion is the only registry schema_version this reader knows.
const SupportedSchemaVersion = 1

// DefaultTimeoutSeconds is the timeout_seconds default for an action.
const DefaultTimeoutSeconds = 300

// Agent flag values.
const (
	AgentAllowed   = "allowed"
	AgentHumanOnly = "human_only"
)

// Action is one registry entry. Defaults are filled in for omitted fields.
type Action struct {
	ID                  string            `json:"id"`
	Label               string            `json:"label"`
	Argv                []string          `json:"argv"`
	Agent               string            `json:"agent"`
	Confirm             bool              `json:"confirm"`
	Destructive         bool              `json:"destructive"`
	RequiresInteractive bool              `json:"requires_interactive"`
	TimeoutSeconds      int               `json:"timeout_seconds"`
	Env                 map[string]string `json:"env"`
	PassEnv             []string          `json:"passEnv"`
	Description         string            `json:"description,omitempty"`
}

// Rule attaches registry actions to items by exact match.
type Rule struct {
	Source      string   `json:"source,omitempty"`
	Type        string   `json:"type,omitempty"`
	MatchKeys   []string `json:"match_keys"`
	MinSeverity string   `json:"min_severity,omitempty"`
	ActionIDs   []string `json:"action_ids"`
}

// Registry is the parsed actions.json. Actions and Rules keep file order.
type Registry struct {
	SchemaVersion int      `json:"schema_version"`
	Actions       []Action `json:"actions"`
	Notifier      string   `json:"notifier,omitempty"`
	Rules         []Rule   `json:"rules"`
}

// Action returns the action with the given id.
func (r *Registry) Action(id string) (Action, bool) {
	if r == nil {
		return Action{}, false
	}
	for _, a := range r.Actions {
		if a.ID == id {
			return a, true
		}
	}
	return Action{}, false
}

// Outcome classifies a load.
type Outcome int

const (
	// OutcomeOK means the file was read.
	OutcomeOK Outcome = iota
	// OutcomeMissing means the file is absent or unreadable.
	OutcomeMissing
	// OutcomeMalformed means the file is not valid JSON, or has a missing or
	// non-integer schema_version. Callers treat it as missing.
	OutcomeMalformed
	// OutcomeNewerSchema means schema_version is higher than this reader knows.
	// Callers treat it as missing.
	OutcomeNewerSchema
)

// Result is what Load returns. Registry is nil unless Outcome is OutcomeOK.
type Result struct {
	Registry *Registry
	Outcome  Outcome
	Err      error
}

// Missing reports whether callers MUST treat the registry as missing.
func (r Result) Missing() bool { return r.Outcome != OutcomeOK }

// Load reads the registry at path. When logger is non-nil, a degraded outcome
// is logged once, at warn level.
func Load(path string, logger *slog.Logger) Result {
	res := load(path)
	if res.Outcome != OutcomeOK && logger != nil {
		logger.Warn("attention actions registry treated as missing",
			"path", path, "error", res.Err)
	}
	return res
}

func load(path string) Result {
	data, err := os.ReadFile(path)
	if err != nil {
		return Result{Outcome: OutcomeMissing, Err: err}
	}
	var head struct {
		SchemaVersion *json.Number `json:"schema_version"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return Result{Outcome: OutcomeMalformed, Err: err}
	}
	if head.SchemaVersion == nil {
		return Result{Outcome: OutcomeMalformed, Err: errors.New("schema_version missing")}
	}
	v, err := head.SchemaVersion.Int64()
	if err != nil {
		return Result{Outcome: OutcomeMalformed, Err: fmt.Errorf("schema_version not an integer: %w", err)}
	}
	if v > SupportedSchemaVersion {
		return Result{
			Outcome: OutcomeNewerSchema,
			Err:     fmt.Errorf("schema_version %d is newer than supported %d", v, SupportedSchemaVersion),
		}
	}
	var reg Registry
	if err := json.Unmarshal(data, &reg); err != nil {
		return Result{Outcome: OutcomeMalformed, Err: err}
	}
	for i := range reg.Actions {
		a := &reg.Actions[i]
		if a.TimeoutSeconds == 0 {
			a.TimeoutSeconds = DefaultTimeoutSeconds
		}
		if a.Env == nil {
			a.Env = map[string]string{}
		}
		if a.PassEnv == nil {
			a.PassEnv = []string{}
		}
	}
	return Result{Registry: &reg, Outcome: OutcomeOK}
}
