// router.go: the router capability's shared JSON wire shapes. The router
// capability is read-only: it exposes a work router's dispatch history (one
// record per dispatch attempt) and a per-role summary of it. The field names
// mirror what a router's own `dispatches --json` prints, so a backend decodes
// that output straight into these types.
package schema

// RouterSchemaVersion is the router capability's own schema version, populated
// into the wire envelope's schemaVersion field by each router dispatch-table
// entry and registered in CurrentSchemaVersions (INV-VER-1).
const RouterSchemaVersion = 1

// RouterAction is one result verb a dispatched handler reported.
type RouterAction struct {
	Verb string      `json:"verb"`
	Refs []RouterRef `json:"refs"`
}

// RouterRef names what a RouterAction applied to.
type RouterRef struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

// RouterDispatch is one dispatch attempt.
type RouterDispatch struct {
	// Time is the RFC3339 instant the attempt ended.
	Time      string `json:"time"`
	Role      string `json:"role"`
	Bead      string `json:"bead"`
	EventType string `json:"eventType,omitempty"`
	EventID   string `json:"eventId,omitempty"`
	Attempt   int    `json:"attempt,omitempty"`
	// WillRetry reports that a failed attempt was handed back for a re-run.
	WillRetry  bool  `json:"willRetry"`
	DurationMS int64 `json:"durationMs,omitempty"`
	// Outcome is "ok", "retried" or "failed".
	Outcome string `json:"outcome"`
	Error   string `json:"error,omitempty"`
	// FailureClass is set when Error is: killed, deadline, unavailable,
	// not-ingested or deterministic.
	FailureClass string         `json:"failureClass,omitempty"`
	Actions      []RouterAction `json:"actions"`
}

// RouterRoleSummary counts one role's dispatch attempts.
type RouterRoleSummary struct {
	Role       string         `json:"role"`
	Dispatches int            `json:"dispatches"`
	ErrorCount int            `json:"errorCount"`
	Errors     map[string]int `json:"errors"`
	Retries    int            `json:"retries"`
	Results    map[string]int `json:"results"`
}

// RouterDispatchesResult is the dispatches op's result.
type RouterDispatchesResult struct {
	Records []RouterDispatch `json:"records"`
	// AsOf is the RFC3339 read time.
	AsOf string `json:"as_of"`
	// Stale is always false: there is no cache fallback (schema uniformity,
	// INV-ASOF-1).
	Stale bool `json:"stale"`
}

// RouterSummaryResult is the summary op's result.
type RouterSummaryResult struct {
	Roles []RouterRoleSummary `json:"roles"`
	AsOf  string              `json:"as_of"`
	Stale bool                `json:"stale"`
}
