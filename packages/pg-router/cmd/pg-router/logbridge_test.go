package main

import (
	"context"
	"testing"
)

func TestResolveServiceName(t *testing.T) {
	for _, tc := range []struct {
		name, svc, attrs, want string
	}{
		{"default", "", "", "pg-router"},
		{"service name env wins", "svc", "service.name=attr", "svc"},
		{"resource attribute fallback", "", "a=b, service.name = attr ,c=d", "attr"},
		{"unrelated attributes", "", "a=b,c=d", "pg-router"},
		{"empty attribute value", "", "service.name=", "pg-router"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("OTEL_SERVICE_NAME", tc.svc)
			t.Setenv("OTEL_RESOURCE_ATTRIBUTES", tc.attrs)
			if got := resolveServiceName(); got != tc.want {
				t.Errorf("resolveServiceName() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNewLogBridge_NoEndpointIsANoOp(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	logs := newLogBridge(context.Background(), "test")
	if logs == nil || logs.Handler == nil {
		t.Fatal("newLogBridge returned no handler")
	}
	if err := logs.Shutdown(context.Background()); err != nil {
		t.Errorf("Shutdown: %v", err)
	}
}
