package scriptout

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestFeatures_DecodeKnownAndUnknownKeys(t *testing.T) {
	var f Features
	in := `{"activity_kinds":["commit"],"search_attributes":["a"],"cache_opt_out":true,"query_params":true,"owns_changes":"yes","queries":{"mine":{"watched":true}},"state":["open"],"future_key":{"x":1}}`
	if err := json.Unmarshal([]byte(in), &f); err != nil {
		t.Fatal(err)
	}
	if !f.CacheOptOut || !f.QueryParams || !f.OwnsChanges {
		t.Errorf("flags = %v %v %v, want all true (a present non-bool flag reads true)", f.CacheOptOut, f.QueryParams, f.OwnsChanges)
	}
	if f.ActivityKinds == nil || f.SearchAttributes == nil || f.Queries["mine"] == nil {
		t.Errorf("typed members not filled: %+v", f)
	}
	if _, ok := f.Extra["future_key"]; !ok {
		t.Errorf("an unknown key must be kept in Extra: %+v", f.Extra)
	}
	if _, ok := f.Extra["state"]; !ok {
		t.Errorf("a backend's own key must be kept in Extra: %+v", f.Extra)
	}
}

func TestFeatures_AbsentKeysKeepTodaysBehavior(t *testing.T) {
	var f Features
	if err := json.Unmarshal([]byte(`{}`), &f); err != nil {
		t.Fatal(err)
	}
	if f.CacheOptOut || f.QueryParams || f.OwnsChanges || f.Queries != nil || !f.IsZero() {
		t.Errorf("empty object must read as the zero value: %+v", f)
	}
	// query_params counts only as the boolean true.
	if err := json.Unmarshal([]byte(`{"query_params":"yes","cache_opt_out":false}`), &f); err != nil {
		t.Fatal(err)
	}
	if f.QueryParams || f.CacheOptOut {
		t.Errorf("query_params:\"yes\" and cache_opt_out:false must read false: %+v", f)
	}
}

func TestFeatures_RoundTripKeepsEveryKey(t *testing.T) {
	in := `{"activity_kinds":["commit"],"cache_opt_out":false,"owns_changes":true,"queries":{"q":{"watched":false}},"zzz":[1,2]}`
	var f Features
	if err := json.Unmarshal([]byte(in), &f); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	var want, got map[string]any
	_ = json.Unmarshal([]byte(in), &want)
	_ = json.Unmarshal(out, &got)
	if !reflect.DeepEqual(want, got) {
		t.Errorf("round trip = %s, want %s", out, in)
	}
}

func TestFeatures_ResponseOmitsEmptyVocabulary(t *testing.T) {
	b, err := json.Marshal(CapabilitiesResponse{ProtocolVersion: 1, SchemaVersions: map[string]int{}, Ops: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"protocolVersion":1,"schemaVersions":{},"ops":[]}` {
		t.Errorf("response = %s", b)
	}
}

func TestFeatures_NewFeaturesRoutesKeys(t *testing.T) {
	f := NewFeatures(map[string]any{FeatureOwnsChanges: true, "state": 1})
	if !f.OwnsChanges || f.Extra["state"] != 1 {
		t.Errorf("NewFeatures = %+v", f)
	}
	if v, ok := f.Get(FeatureOwnsChanges); !ok || v != true {
		t.Errorf("Get = %v, %v", v, ok)
	}
}

func TestFeatures_RejectsNonObject(t *testing.T) {
	var f Features
	if err := json.Unmarshal([]byte(`[1]`), &f); err == nil {
		t.Error("an array must not decode as features")
	}
}
