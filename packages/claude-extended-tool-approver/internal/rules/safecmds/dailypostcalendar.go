package safecmds

// dailyPostCalendarValueFlags are the daily-post-calendar flags that take one
// value. The command makes one read-only pg-connector calendar list call and
// prints JSON, so every flag only tunes how the events are classified.
var dailyPostCalendarValueFlags = map[string]bool{
	"--calendar":          true,
	"--self-email":        true,
	"--working-hours":     true,
	"--meeting-statuses":  true,
	"--max-meeting-hours": true,
	"--out-pattern":       true,
	"--horizon-days":      true,
	"--timeout":           true,
}

// dailyPostCalendarIssue returns why args are not a read-only
// `daily-post-calendar --calendar NAME [flags]`, or "". Any other argument
// (the command itself exits 2 on one) and a missing or repeated flag are not
// approved, and every operand must be statically known.
func dailyPostCalendarIssue(args []string) string {
	if argsHaveDynamicExpansion(args) {
		return "daily-post-calendar has a dynamically expanded argument, so its operands are not statically known"
	}
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !dailyPostCalendarValueFlags[a] || i+1 >= len(args) || seen[a] {
			return "daily-post-calendar operand " + a + " is not approved (only --calendar NAME and the documented value flags, each once)"
		}
		seen[a] = true
		i++
	}
	if !seen["--calendar"] {
		return "daily-post-calendar has no --calendar NAME"
	}
	return ""
}
