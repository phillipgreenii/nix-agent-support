package supervisor

import (
	"strings"
	"time"
)

// The messages the daemon submits to a session on the ladder's nudge and
// interrupt rungs. Neither starts with "/" (a leading slash would run as a
// slash command) and each is one line. Both name the reason, state an upper
// bound as an absolute local time (meter promotions ignore the grace windows,
// so the bound is not a promise, and a resend carries the same still-correct
// deadline), ask the assistant to run `pg-assistants exit` as a command on its
// own (a session is started allowing exactly that command, so a chained form
// such as `cd x && pg-assistants exit` would stop on a permission prompt
// nobody answers) as its last action and to end its turn, and say never to
// wait for input, because nobody is attached. A message can be handed over
// twice (the hand-off is at least once), so both end by saying to ignore them
// when the work is already done.

const (
	sender    = "[pg-assistants]"
	exitSteps = "run `pg-assistants exit` as a command on its own (not chained with anything else) as your last action, and end your turn. " +
		"Never wait for input: nobody is attached to this session."
	ignoreIfDone = " If you have already done this, ignore this message."
	notesAsked   = "write your notes or handoff as your AGENTS.md asks"
)

// NudgeText asks the session to wrap up by deadline (the nudge's At plus
// grace.interrupt, printed as HH:MM in loc; nil means UTC): finish its
// current step, write its notes, run `pg-assistants exit` and end its turn.
func NudgeText(reason string, deadline time.Time, loc *time.Location) string {
	return sender + " Time to wrap up this session" + because(reason) +
		". Please finish your current step by " + clock(deadline, loc) + ", sooner if context keeps growing, " +
		notesAsked + ", then " + exitSteps + ignoreIfDone
}

// StopText follows an interrupt: stop now, write the notes, run
// `pg-assistants exit` and end the turn. deadline is the interrupt's At plus
// grace.kill, the latest time the session is stopped.
func StopText(reason string, deadline time.Time, loc *time.Location) string {
	return sender + " Stop now" + because(reason) + ". You will be stopped by " + clock(deadline, loc) +
		" at the latest, sooner if context stays at the limit. Write your notes or handoff as your AGENTS.md asks, then " +
		exitSteps + ignoreIfDone
}

// clock is t as HH:MM in loc (UTC when loc is nil).
func clock(t time.Time, loc *time.Location) string {
	if loc == nil {
		loc = time.UTC
	}
	return t.In(loc).Format("15:04")
}

// because is the reason in parentheses, on one line; empty for no reason.
func because(reason string) string {
	reason = strings.Join(strings.Fields(reason), " ")
	if reason == "" {
		return ""
	}
	return " (" + reason + ")"
}
