// fingerprint.go: the normalized alert fingerprint,
// "<rule_uid>|<k=v pairs sorted by key, joined with commas, no escaping>",
// minus every label that is not part of an alert's identity. The same
// function is implemented by pg-router-probe (a separate Go module) and, in
// jq, by the deployment repo's triage; all of them run the one golden vector
// file testdata/alert-fingerprint-vectors.json, whose excluded_labels list
// each implementation's own list MUST equal (the external label key `origin`
// is hard-coded here for that reason).
package internal

import (
	"sort"
	"strings"
)

// excludedLabels is the explicit part of the excluded set; labels of the form
// __name__ are excluded too (isExcludedLabel). Sorted, so a test can compare
// it with the golden file's list directly.
var excludedLabels = []string{
	"alertname",
	"datasource_uid",
	"escalation",
	"grafana_folder",
	"inhibited_by",
	"origin",
	"otel_scope_name",
	"otel_scope_version",
	"process_runtime_description",
	"process_runtime_name",
	"process_runtime_version",
	"ref_id",
	"rule_uid",
	"service_version",
	"telemetry_sdk_language",
	"telemetry_sdk_name",
	"telemetry_sdk_version",
}

func isExcludedLabel(k string) bool {
	if len(k) > 4 && strings.HasPrefix(k, "__") && strings.HasSuffix(k, "__") {
		return true
	}
	i := sort.SearchStrings(excludedLabels, k)
	return i < len(excludedLabels) && excludedLabels[i] == k
}

// fingerprint renders the normalized fingerprint of an alert instance.
func fingerprint(ruleUID string, labels map[string]string) string {
	pairs := make([]string, 0, len(labels))
	keys := make([]string, 0, len(labels))
	for k := range labels {
		if !isExcludedLabel(k) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		pairs = append(pairs, k+"="+labels[k])
	}
	return ruleUID + "|" + strings.Join(pairs, ",")
}

// normalizeFingerprint rewrites a stored or live fingerprint into normalized
// form: excluded labels are dropped (with the comma-split continuation
// fragments of a dropped value) and the remaining pairs sorted by key. A
// value with no "|" is returned unchanged. It is idempotent.
func normalizeFingerprint(fp string) string {
	uid, rest, ok := strings.Cut(fp, "|")
	if !ok {
		return fp
	}
	type pair struct{ key, text string }
	var kept []pair
	inExcluded := false
	for _, p := range strings.Split(rest, ",") {
		k, _, hasEq := strings.Cut(p, "=")
		switch {
		case hasEq && isExcludedLabel(k):
			inExcluded = true
		case !hasEq && inExcluded:
			// continuation of a comma-containing excluded value
		case !hasEq:
			if n := len(kept); n > 0 {
				kept[n-1].text += "," + p // continuation of a kept value
			}
			inExcluded = false
		default:
			inExcluded = false
			kept = append(kept, pair{key: k, text: p})
		}
	}
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].key < kept[j].key })
	texts := make([]string, len(kept))
	for i, p := range kept {
		texts[i] = p.text
	}
	return uid + "|" + strings.Join(texts, ",")
}
