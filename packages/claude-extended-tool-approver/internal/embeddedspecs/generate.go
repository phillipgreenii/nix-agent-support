package embeddedspecs

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/specfmt"
)

// sourceCitation is the interim, provenance-truthful citation every
// marshalled fact carries in this packet's own scope (Phase 1 packet 1.2,
// tc-o14i5.2.2). Phase 3 back-fills real per-fact help/man/source-line
// citations; this packet's own Contract text explicitly allows the interim
// value: "where a fact currently has no independently-verifiable
// help/man/source-line citation beyond 'this is what registry.go already
// encodes,' this packet MAY use that provenance itself ... as the interim
// citation value; it is not a placeholder/TBD marker."
func sourceCitation(commandName string) specfmt.Citation {
	return specfmt.Citation{Source: fmt.Sprintf("internal/cmddesc/registry.go: cmddesc.DefaultRegistry()[%q]", commandName)}
}

// isThinCitation mirrors internal/speclint's thin-citation test: the interim
// placeholder shape sourceCitation stamps. Kept as a local copy (speclint
// imports this package's neighbours, not the reverse) — the two MUST agree.
func isThinCitation(c specfmt.Citation) bool {
	return c.Source != "" && strings.Contains(c.Source, "registry.go") && strings.Contains(c.Source, "DefaultRegistry()")
}

// LoadSpecs reads every KindCommand spec JSON file directly under dir (the
// shape WriteSpecs writes), keyed by command name. Non-spec siblings such as
// help-hashes*.json decode to a zero-value Spec and are skipped. A missing
// dir is an empty result, not an error: the first generation has no prior.
func LoadSpecs(dir string) (map[string]specfmt.Spec, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]specfmt.Spec{}, nil
		}
		return nil, fmt.Errorf("embeddedspecs: reading %s: %w", dir, err)
	}
	out := map[string]specfmt.Spec{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, fmt.Errorf("embeddedspecs: read %s: %w", e.Name(), err)
		}
		var sp specfmt.Spec
		if err := json.Unmarshal(data, &sp); err != nil {
			return nil, fmt.Errorf("embeddedspecs: decode %s: %w", e.Name(), err)
		}
		if sp.Kind != specfmt.KindCommand || sp.Command == nil {
			continue
		}
		out[sp.Command.Name] = sp
	}
	return out, nil
}

// BuildSpecsPreserving is BuildSpecs plus citation preservation: every fact
// whose entry in prior already carries a REAL (non-thin) citation at the same
// address keeps it, so regenerating after a registry change re-marshals the
// schema facts without discarding the per-fact help/man/source citations a
// back-fill (tc-o14i5.4.3) or an author (the ceta-spec-gen skill) recorded. A
// fact with no prior real citation gets the interim thin one and is then a
// HARD lint finding until an author cites it — which is the point: a new fact
// cannot slip in uncited.
func BuildSpecsPreserving(reg cmddesc.Registry, prior map[string]specfmt.Spec) (map[string]specfmt.Spec, error) {
	out, err := BuildSpecs(reg)
	if err != nil {
		return nil, err
	}
	for name, sp := range out {
		old, ok := prior[name]
		if !ok || old.Command == nil || sp.Command == nil {
			continue
		}
		overlayCitations(sp.Command, *old.Command)
	}
	return out, nil
}

// overlayCitations copies src's real citations onto dst wherever the same
// address exists in both (command-level keys, flags by spelling, positionals,
// implicit effects matched by role/operation/target, subcommands recursively).
func overlayCitations(dst *specfmt.CommandSpecV1, src specfmt.CommandSpecV1) {
	// Every real command-level citation is kept — including keys the marshaller
	// itself never emits (speclint's `dangerFlagInert:<flag>` justifications
	// are hand-authored, tc-6v2dm) — so a regeneration can never drop one.
	if dst.Citations == nil && len(src.Citations) > 0 {
		dst.Citations = map[string]specfmt.Citation{}
	}
	for k, c := range src.Citations {
		if !isThinCitation(c) && c.Source != "" {
			dst.Citations[k] = c
		}
	}
	for name, f := range dst.Flags {
		if sf, ok := src.Flags[name]; ok && !isThinCitation(sf.Citation) && sf.Citation.Source != "" {
			f.Citation = sf.Citation
			dst.Flags[name] = f
		}
	}
	if !isThinCitation(src.Positionals.Citation) && src.Positionals.Citation.Source != "" {
		dst.Positionals.Citation = src.Positionals.Citation
	}
	for i := range dst.ImplicitEffects {
		for _, se := range src.ImplicitEffects {
			if se.Role == dst.ImplicitEffects[i].Role && se.Target == dst.ImplicitEffects[i].Target && !isThinCitation(se.Citation) && se.Citation.Source != "" {
				dst.ImplicitEffects[i].Citation = se.Citation
				break
			}
		}
	}
	for name, sub := range dst.Subcommands {
		if ssub, ok := src.Subcommands[name]; ok {
			overlayCitations(&sub, ssub)
			dst.Subcommands[name] = sub
		}
	}
}

// BuildSpecs marshals every entry of reg (keyed by registry name, so all 45
// of DefaultRegistry()'s names -- 42 schema values plus the 3 renamed(...)
// aliases sh/[/gawk -- each become their own spec, since renamed(...)
// returns a distinct CommandSchema value with only its Name field changed)
// into a specfmt.Spec of KindCommand, with every fact-bearing element's
// Citation populated per citationsFor.
func BuildSpecs(reg cmddesc.Registry) (map[string]specfmt.Spec, error) {
	names := reg.Names()
	out := make(map[string]specfmt.Spec, len(names))
	for _, name := range names {
		schema, ok := reg.Lookup(name)
		if !ok {
			return nil, fmt.Errorf("embeddedspecs: registry reported name %q via Names() but Lookup failed", name)
		}
		citations := citationsFor(schema, "", sourceCitation(name))
		v1, err := specfmt.FromSchema(schema, citations)
		if err != nil {
			return nil, fmt.Errorf("embeddedspecs: FromSchema(%q): %w", name, err)
		}
		out[name] = specfmt.Spec{
			Version: specfmt.FormatVersion,
			Kind:    specfmt.KindCommand,
			Name:    name,
			Command: &v1,
		}
	}
	return out, nil
}

// citationsFor walks schema the same way specfmt.FromSchema's own (exported,
// public-contract) doc comment documents its citation-key scheme: the
// citationKey* constants for the schema's own top-level scalar facts
// (spelled out literally below, since they are unexported in specfmt but
// their SPELLING is part of FromSchema's documented public contract, not an
// internal peek), "flag:<spelling>" per Flags entry, "positionals" for the
// Positionals block, "implicitEffect:<index>" per ImplicitEffects entry, and
// "subcommand:<name>:<key>" recursively. Every key gets the SAME interim
// citation (cite) -- see sourceCitation's doc comment for why a single
// shared value is this packet's own scope, not a per-fact one.
func citationsFor(schema cmddesc.CommandSchema, prefix string, cite specfmt.Citation) map[string]specfmt.Citation {
	out := map[string]specfmt.Citation{
		prefix + "provenance":  cite,
		prefix + "stdin":       cite,
		prefix + "stdout":      cite,
		prefix + "unknownFlag": cite,
		prefix + "positionals": cite,
	}
	if schema.NumericCount {
		out[prefix+"numericCount"] = cite
	}
	if schema.LongOptionPrefix {
		out[prefix+"longOptionPrefix"] = cite
	}
	if schema.BareSubcommand != "" {
		out[prefix+"bareSubcommand"] = cite
	}
	if schema.Interpreter != "" {
		out[prefix+"interpreter"] = cite
	}
	for name := range schema.Flags {
		out[prefix+"flag:"+name] = cite
	}
	for i := range schema.ImplicitEffects {
		out[fmt.Sprintf("%simplicitEffect:%d", prefix, i)] = cite
	}
	for name, sub := range schema.Subcommands {
		for k, v := range citationsFor(sub, fmt.Sprintf("%ssubcommand:%s:", prefix, name), cite) {
			out[k] = v
		}
	}
	return out
}

// filenameFor returns a filesystem-safe filename (no directory) for a
// registry name. Every name but two is already a safe bare filename; "." (the
// `source` alias) is spelled "dot-source.json" so it is not a hidden file; "["
// (the test/[ alias, cmddesc/registry.go's renamed(testSchema, "[")) is
// spelled out instead of written as a literal "[.json" so a directory
// listing of data/ does not read as truncated/broken. The Repository's own
// merge key is Spec.Name (see specfmt/repository.go's key type), never the
// filename, so this mapping is purely cosmetic and carries no behavior.
func filenameFor(name string) string {
	if name == "[" {
		return "bracket-test.json"
	}
	if name == "." {
		return "dot-source.json"
	}
	return name + ".json"
}

// marshalSpec renders one spec as indented JSON with a trailing newline and
// WITHOUT json's default HTML escaping: the committed data files carry literal
// "<", ">" and "&" in their citation text (usage synopses such as
// "<id>"), and json.MarshalIndent would rewrite each as \u003c/\u003e/\u0026,
// a byte-level diff the repo formatter does not normalise (pg2-jk8bc).
func marshalSpec(spec specfmt.Spec) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(spec); err != nil {
		return nil, err
	}
	return collapseScalarArrays(buf.Bytes()), nil
}

// prettierPrintWidth is the formatter's line width; the committed data files
// are prettier-formatted, which keeps an array of scalars on one line when it
// fits.
const prettierPrintWidth = 80

// collapseScalarArrays rewrites the encoder's one-element-per-line scalar
// arrays the way the repo formatter (prettier) lays them out: on a single
// line when the whole line fits in prettierPrintWidth. Without it a bare
// genspecs run differs byte-for-byte from the committed (formatted) files and
// every regeneration shows phantom churn. Arrays holding objects or arrays,
// and scalar arrays too long to fit, are left expanded, as prettier does.
func collapseScalarArrays(in []byte) []byte {
	lines := strings.Split(string(in), "\n")
	out := make([]string, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if !strings.HasSuffix(line, "[") {
			out = append(out, line)
			continue
		}
		var elems []string
		j := i + 1
		for ; j < len(lines); j++ {
			t := strings.TrimSpace(lines[j])
			if t == "]" || t == "]," {
				break
			}
			if t == "" || strings.HasSuffix(t, "{") || strings.HasSuffix(t, "[") || strings.HasPrefix(t, "{") || strings.HasPrefix(t, "}") {
				j = len(lines)
				break
			}
			elems = append(elems, strings.TrimSuffix(t, ","))
		}
		if j >= len(lines) || len(elems) == 0 {
			out = append(out, line)
			continue
		}
		joined := line + strings.Join(elems, ", ") + strings.TrimSpace(lines[j])
		if len(joined) > prettierPrintWidth {
			out = append(out, line)
			continue
		}
		out = append(out, joined)
		i = j
	}
	return []byte(strings.Join(out, "\n"))
}

// WriteSpecs (re)writes dir with one indented JSON file per spec, removing
// any STALE SPEC file first (a command spec file whose name is no longer in
// specs) so a future DefaultRegistry() rename or removal does not leave an
// orphaned data/*.json behind (the Repository would otherwise still load and
// merge it as a phantom entry). Non-spec siblings in dir — help-hashes.json
// and its per-GOOS overlays, written by `spec-drift-check --record` — are NEVER
// removed: they are committed data this generator does not own (an earlier
// revision removed the whole directory, which silently deleted them). Run this
// repo's formatter/pre-commit hooks over dir afterward before committing, the
// same convention cmd/legacyextract's own sibling generator documents.
func WriteSpecs(dir string, specs map[string]specfmt.Spec) error {
	existing, err := LoadSpecs(dir)
	if err != nil {
		return err
	}
	for name := range existing {
		if _, keep := specs[name]; keep {
			continue
		}
		stale := filepath.Join(dir, filenameFor(name))
		if err := os.Remove(stale); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("embeddedspecs: removing stale %s: %w", stale, err)
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("embeddedspecs: creating %s: %w", dir, err)
	}
	for name, spec := range specs {
		data, err := marshalSpec(spec)
		if err != nil {
			return fmt.Errorf("embeddedspecs: marshal %q: %w", name, err)
		}
		path := filepath.Join(dir, filenameFor(name))
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return fmt.Errorf("embeddedspecs: write %s: %w", path, err)
		}
	}
	return nil
}
