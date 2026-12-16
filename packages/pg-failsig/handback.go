package failsig

import (
	"regexp"
	"strings"
)

// handbackLine matches the first line of a worker's hand-back comment:
//
//	HANDBACK reason=<git-auth|permission-denied|needs-person|transient|other>: <one sentence>
//
// The reason token is captured; the sentence after it is free text.
var handbackLine = regexp.MustCompile(`^HANDBACK reason=([a-z-]+)\b`)

// handbackReasons maps the reason token a worker states to its signature. The
// token "other" (and any token not listed) has no row: the comment is then
// classified as raw text by [Classify], exactly as a comment with no HANDBACK
// line is.
var handbackReasons = map[string]Signature{
	"git-auth":          GitAuth,
	"permission-denied": PermissionDenied,
	"needs-person":      NeedsPerson,
	"transient":         Transient,
}

// ClassifyHandback names why a worker handed a bead back from its hand-back
// comment. The worker's own statement comes first: when the first non-blank
// line is a HANDBACK line with a reason the table knows, that reason decides
// and the evidence is that redacted, bounded line. Any other comment, and a
// HANDBACK line whose reason is "other" or not listed, is classified as raw
// text by [Classify]. The result is never an empty Signature; a comment no row
// matches is [Unknown] with empty evidence, as [Classify] returns it.
func ClassifyHandback(comment string) Result {
	first := ""
	for _, ln := range strings.Split(comment, "\n") {
		if t := strings.TrimSpace(ln); t != "" {
			first = t
			break
		}
	}
	if m := handbackLine.FindStringSubmatch(first); m != nil {
		if sig, ok := handbackReasons[m[1]]; ok {
			return Result{Signature: sig, Evidence: strings.TrimSpace(cut(Redact(first), 0, MaxEvidenceLen))}
		}
	}
	return Classify(comment)
}
