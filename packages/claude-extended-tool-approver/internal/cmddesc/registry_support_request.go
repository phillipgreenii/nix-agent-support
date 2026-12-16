package cmddesc

// The `support-request` helper (packages/support-request): files, lists and answers
// support-request beads. Every verb is a leaf under the root; the verb comes first and
// every flag, the global ones included, comes after it.
//
// Effect model: the flags are inert literals (ids, closed words, paths of scratch files
// the caller wrote moments earlier, a tracker root), exactly as `pb` is modeled
// (registry_pb.go): a path-read fact would be judged against a project root that
// never contains the scratch file and would abstain on every real call. The four
// verbs that only read (`list`, `pending`, `blocks`, `open`) declare no effect; every
// other verb is a beads bookkeeping write (`bd create|update|close` plus a read-back),
// the same class `handoff-create` and `hand-to-human` already are.
//
// `decline` is DELIBERATELY ABSENT, so it abstains. Operator ruling (Phillip,
// 2026-12-10), verbatim: "approve everywhere except when declining. decline will be
// abstained". The schema never reads whether a session is attended: an abstain leaves
// the call to the session's own permission handling, which prompts the operator in an
// attended session and refuses in an unattended one.
//
// Any other verb or flag is absent too, so it abstains (UnknownFlagInsufficient). The
// live rule (internal/rules/supportrequest) is the half of this policy that decides in
// the hook; a parity test pins the two together.

// supportRequestGlobalFlags are the flags every verb takes after its name.
func supportRequestGlobalFlags() map[string]FlagSpec {
	return map[string]FlagSpec{
		"--bd-dir": literal1, "--actor": literal1, "--json": inert,
		"-h": inert, "--help": inert,
	}
}

// supportRequestBodyFlags are the text-part flags `file` and `amend --replace` share.
var supportRequestBodyFlags = []string{
	"--title-file", "--ask-file", "--context-file", "--options-file", "--recommendation-file",
	"--steps-file", "--where-file", "--success-file", "--report-file", "--evidence-file",
	"--preserved-file",
}

func supportRequestLeaf(verb string, writes bool, value []string, boolean []string) CommandSchema {
	flags := supportRequestGlobalFlags()
	for _, f := range value {
		flags[f] = literal1
	}
	for _, f := range boolean {
		flags[f] = inert
	}
	s := CommandSchema{
		Name:         verb,
		Provenance:   "support-request " + verb + " --help (support-request built from packages/support-request, 2026-12-16)",
		Flags:        flags,
		Positionals:  PositionalSpec{Rest: Unmodeled},
		Stdin:        StdinNever,
		Stdout:       StdoutMetadata,
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
	}
	if writes {
		s.ImplicitEffects = []ImplicitEffect{writesBeads}
	}
	return s
}

var supportRequestSchema = func() CommandSchema {
	file := append([]string{
		"--blocks", "--kind", "--rung", "--label", "--meta", "--stop-filed", "--stop-linked",
	}, supportRequestBodyFlags...)
	amend := append([]string{"--request", "--by", "--heading", "--text-file"}, supportRequestBodyFlags...)
	return CommandSchema{
		Name:         "support-request",
		Provenance:   "support-request --help (support-request built from packages/support-request, 2026-12-16)",
		Flags:        map[string]FlagSpec{"-h": inert, "--help": inert, "-v": inert, "--version": inert},
		UnknownFlag:  UnknownFlagInsufficient,
		EndOfOptions: true,
		Subcommands: map[string]CommandSchema{
			"file":        supportRequestLeaf("file", true, file, nil),
			"add-bead":    supportRequestLeaf("add-bead", true, []string{"--request", "--bead", "--context-file", "--stop-filed", "--stop-linked"}, nil),
			"release":     supportRequestLeaf("release", true, []string{"--bead"}, nil),
			"rollback":    supportRequestLeaf("rollback", true, []string{"--bead", "--withdraw", "--unlink"}, nil),
			"list":        supportRequestLeaf("list", false, []string{"--bead", "--status", "--filed-by"}, nil),
			"pending":     supportRequestLeaf("pending", false, []string{"--bead"}, nil),
			"blocks":      supportRequestLeaf("blocks", false, []string{"--request"}, nil),
			"open":        supportRequestLeaf("open", false, []string{"--rung"}, nil),
			"fold":        supportRequestLeaf("fold", true, []string{"--bead", "--request"}, nil),
			"respond":     supportRequestLeaf("respond", true, []string{"--request", "--responder", "--resolution", "--response-file"}, nil),
			"ask-context": supportRequestLeaf("ask-context", true, []string{"--request", "--rung", "--title-file", "--ask-file", "--context-file", "--label"}, nil),
			"hand-up":     supportRequestLeaf("hand-up", true, []string{"--request", "--from", "--findings-file", "--backend", "--also-remove"}, nil),
			"send-back":   supportRequestLeaf("send-back", true, []string{"--request", "--responder", "--note-file"}, nil),
			"not-now":     supportRequestLeaf("not-now", true, []string{"--request", "--responder", "--until"}, nil),
			"withdraw":    supportRequestLeaf("withdraw", true, []string{"--request", "--responder", "--reason-file"}, nil),
			"cancel-work": supportRequestLeaf("cancel-work", true, []string{"--bead", "--responder", "--reason-file"}, nil),
			"amend":       supportRequestLeaf("amend", true, amend, []string{"--append", "--replace"}),
		},
	}
}()
