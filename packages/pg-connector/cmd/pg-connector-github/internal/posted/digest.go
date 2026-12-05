package posted

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// DigestComment is one comment of a review as the digest sees it.
type DigestComment struct {
	ID   string
	Body string
}

// ReviewDigest is the whole-review digest review_submit and review_pending
// return: a hash over the review id, the review body and every comment id and
// body, comments sorted by id (then body) so the host's listing order does not
// matter. Any edit to the body or to any comment changes it. It is
// length-prefixed field by field, so no two different reviews share an input
// string.
func ReviewDigest(reviewID, body string, comments []DigestComment) string {
	cs := append([]DigestComment(nil), comments...)
	sort.Slice(cs, func(i, j int) bool {
		if cs[i].ID != cs[j].ID {
			return cs[i].ID < cs[j].ID
		}
		return cs[i].Body < cs[j].Body
	})
	h := sha256.New()
	put := func(s string) {
		h.Write([]byte(strconv.Itoa(len(s))))
		h.Write([]byte{':'})
		h.Write([]byte(s))
	}
	put(reviewID)
	put(body)
	put(strconv.Itoa(len(cs)))
	for _, c := range cs {
		put(c.ID)
		put(c.Body)
	}
	return hex.EncodeToString(h.Sum(nil))
}

var (
	sectionBlockRE = regexp.MustCompile(`(?s)<!-- pg-section head=[0-9a-f]{` + strconv.Itoa(SectionHeadLen) + `} -->.*?` + regexp.QuoteMeta(SectionClose))
	attributionRE  = regexp.MustCompile(`(?m)^\*Posted by pg-connector at [0-9a-fA-F]{1,7}\.\*[ \t]*$`)
	savedAtRE      = regexp.MustCompile(`(?m)^Saved at [0-9a-fA-F]{1,7}; PR head was [0-9a-fA-F]{1,7} when saved\.[ \t]*$`)
)

// BodyToolGenerated reports whether a review body holds only text the tool
// wrote: per-head sections, the attribution line and the "Saved at" line. Any
// other non-blank text (typed by the operator or anyone else) makes it false.
func BodyToolGenerated(body string) bool {
	rest := sectionBlockRE.ReplaceAllString(body, "")
	rest = attributionRE.ReplaceAllString(rest, "")
	rest = savedAtRE.ReplaceAllString(rest, "")
	return strings.TrimSpace(rest) == ""
}
