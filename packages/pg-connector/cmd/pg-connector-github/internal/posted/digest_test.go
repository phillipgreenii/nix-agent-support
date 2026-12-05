package posted

import "testing"

func TestReviewDigestChangesOnAnyEdit(t *testing.T) {
	base := []DigestComment{{ID: "c1", Body: "one"}, {ID: "c2", Body: "two"}}
	d := ReviewDigest("r1", "body", base)
	if d == "" || d != ReviewDigest("r1", "body", base) {
		t.Fatalf("digest must be non-empty and stable: %q", d)
	}
	reordered := []DigestComment{base[1], base[0]}
	if ReviewDigest("r1", "body", reordered) != d {
		t.Error("comment order must not change the digest")
	}
	for name, got := range map[string]string{
		"review id":     ReviewDigest("r2", "body", base),
		"body":          ReviewDigest("r1", "body!", base),
		"comment body":  ReviewDigest("r1", "body", []DigestComment{{ID: "c1", Body: "one."}, base[1]}),
		"comment id":    ReviewDigest("r1", "body", []DigestComment{{ID: "c9", Body: "one"}, base[1]}),
		"comment added": ReviewDigest("r1", "body", append(append([]DigestComment(nil), base...), DigestComment{ID: "c3"})),
		"comment gone":  ReviewDigest("r1", "body", base[:1]),
		"field shift":   ReviewDigest("r1", "bod", []DigestComment{{ID: "yc1", Body: "one"}, base[1]}),
	} {
		if got == d {
			t.Errorf("an edit to the %s did not change the digest", name)
		}
	}
}

func TestBodyToolGenerated(t *testing.T) {
	sec := "<!-- pg-section head=0123456789ab -->\nfindings\n\nmore\n<!-- /pg-section -->"
	attr := "*Posted by pg-connector at 0123456.*"
	saved := "Saved at 0123456; PR head was 89abcde when saved."
	cases := []struct {
		name, body string
		want       bool
	}{
		{"empty", "", true},
		{"attribution only", attr, true},
		{"section", sec, true},
		{"two sections and saved-at", sec + "\n\n" + sec + "\n\n" + saved, true},
		{"attribution and saved-at", attr + "\n\n" + saved, true},
		{"foreign text", "please look at this", false},
		{"foreign text beside a section", "my note\n\n" + sec, false},
		{"foreign text after attribution", attr + "\n\nmy note", false},
		{"unclosed section is foreign", "<!-- pg-section head=0123456789ab -->\nfindings", false},
		{"edited attribution line", "*Posted by pg-connector at 0123456.* and me", false},
	}
	for _, c := range cases {
		if got := BodyToolGenerated(c.body); got != c.want {
			t.Errorf("%s: BodyToolGenerated = %t, want %t", c.name, got, c.want)
		}
	}
}
