package main

import "testing"

func TestResolveLogServiceName(t *testing.T) {
	cases := []struct {
		name, svc, attrs, want string
	}{
		{"default", "", "", "pg-desk-serve"},
		{"env wins", "a", "service.name=b", "a"},
		{"resource attr", "", "k=v, service.name=b", "b"},
		{"blank attr falls back", "", "service.name= ", "pg-desk-serve"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("OTEL_SERVICE_NAME", c.svc)
			t.Setenv("OTEL_RESOURCE_ATTRIBUTES", c.attrs)
			if got := resolveLogServiceName(); got != c.want {
				t.Fatalf("got %q want %q", got, c.want)
			}
		})
	}
}

func TestNewLogBridgeNoEndpointIsNoop(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	logs := newLogBridge(t.Context(), "test")
	if logs == nil || logs.Handler == nil {
		t.Fatal("expected a handler")
	}
	if err := logs.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}
