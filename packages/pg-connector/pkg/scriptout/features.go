package scriptout

import (
	"encoding/json"
	"fmt"
)

// Wire keys of the typed Features members.
const (
	FeatureActivityKinds    = "activity_kinds"
	FeatureSearchAttributes = "search_attributes"
	FeatureCacheOptOut      = "cache_opt_out"
	FeatureQueryParams      = "query_params"
	FeatureOwnsChanges      = "owns_changes"
	FeatureQueries          = "queries"
)

// Features is the typed form of the capabilities response's "vocabulary"
// member. On the wire it stays one JSON object: the six keys the umbrella
// reads are typed members, and every other key (a backend's own state and
// priority lists, for example, or a key a newer backend added) is kept in
// Extra, so an unknown key is never an error.
//
// A flag key (cache_opt_out, owns_changes) reads true when the key is present
// with any value but the boolean false; query_params reads true only for the
// boolean true. An absent key reads as false for all three.
type Features struct {
	// ActivityKinds is the value of the activity_kinds key, as decoded.
	ActivityKinds any
	// SearchAttributes is the value of the search_attributes key, as decoded.
	SearchAttributes any
	// CacheOptOut is true when the backend opts out of the entity cache.
	CacheOptOut bool
	// QueryParams is true when the backend accepts query parameters.
	QueryParams bool
	// OwnsChanges is true when the backend owns its change feed.
	OwnsChanges bool
	// Queries is the backend's own queries declaration, keyed by name.
	Queries map[string]any
	// Extra holds every other key of the object.
	Extra map[string]any

	// declaredFalse records a flag key that was present as the boolean false,
	// so a decode then encode keeps the key.
	declaredFalse map[string]bool
}

// NewFeatures builds Features from a plain key map, routing the six known
// keys to their typed members and every other key to Extra.
func NewFeatures(m map[string]any) Features {
	var f Features
	for k, v := range m {
		f.set(k, v)
	}
	return f
}

func flagValue(v any) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return true
}

func (f *Features) set(k string, v any) {
	switch k {
	case FeatureActivityKinds:
		f.ActivityKinds = v
	case FeatureSearchAttributes:
		f.SearchAttributes = v
	case FeatureCacheOptOut:
		f.CacheOptOut = flagValue(v)
		f.noteFlag(k, v)
	case FeatureOwnsChanges:
		f.OwnsChanges = flagValue(v)
		f.noteFlag(k, v)
	case FeatureQueryParams:
		b, _ := v.(bool)
		f.QueryParams = b
		f.noteFlag(k, v)
	case FeatureQueries:
		if q, ok := v.(map[string]any); ok {
			f.Queries = q
			return
		}
		f.putExtra(k, v)
	default:
		f.putExtra(k, v)
	}
}

func (f *Features) noteFlag(k string, v any) {
	if b, ok := v.(bool); ok && !b {
		if f.declaredFalse == nil {
			f.declaredFalse = map[string]bool{}
		}
		f.declaredFalse[k] = true
	}
}

func (f *Features) putExtra(k string, v any) {
	if f.Extra == nil {
		f.Extra = map[string]any{}
	}
	f.Extra[k] = v
}

// Map returns the features as the plain key map of the wire object.
func (f Features) Map() map[string]any {
	m := make(map[string]any, len(f.Extra)+6)
	for k, v := range f.Extra {
		m[k] = v
	}
	if f.ActivityKinds != nil {
		m[FeatureActivityKinds] = f.ActivityKinds
	}
	if f.SearchAttributes != nil {
		m[FeatureSearchAttributes] = f.SearchAttributes
	}
	if f.CacheOptOut || f.declaredFalse[FeatureCacheOptOut] {
		m[FeatureCacheOptOut] = f.CacheOptOut
	}
	if f.QueryParams || f.declaredFalse[FeatureQueryParams] {
		m[FeatureQueryParams] = f.QueryParams
	}
	if f.OwnsChanges || f.declaredFalse[FeatureOwnsChanges] {
		m[FeatureOwnsChanges] = f.OwnsChanges
	}
	if f.Queries != nil {
		m[FeatureQueries] = f.Queries
	}
	return m
}

// Get returns the value of key as the wire object carries it.
func (f Features) Get(key string) (any, bool) {
	v, ok := f.Map()[key]
	return v, ok
}

// IsZero reports whether the object would be empty; it lets a Features member
// be left out of a response with the omitzero tag.
func (f Features) IsZero() bool { return len(f.Map()) == 0 }

// MarshalJSON writes the features as one JSON object.
func (f Features) MarshalJSON() ([]byte, error) { return json.Marshal(f.Map()) }

// UnmarshalJSON reads a JSON object, keeping unknown keys in Extra. A JSON
// null leaves the value empty.
func (f *Features) UnmarshalJSON(b []byte) error {
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return fmt.Errorf("scriptout: features: %w", err)
	}
	*f = NewFeatures(m)
	return nil
}
