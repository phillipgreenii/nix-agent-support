package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/phillipgreenii/x/otelsetup/otellog"
)

// logServiceName is the service.name pg-desk serve's OTLP logs carry when
// neither OTEL_SERVICE_NAME nor OTEL_RESOURCE_ATTRIBUTES names one.
const logServiceName = "pg-desk-serve"

// logScope is the instrumentation scope name of the OTLP log bridge.
const logScope = "github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk"

// newLogBridge builds the OTLP/HTTP log bridge from the standard OTEL_* env
// vars. otellog takes an explicit Config rather than reading the environment,
// so they are read here. With no OTEL_EXPORTER_OTLP_ENDPOINT the bridge is a
// no-op, and a bridge that fails to initialise degrades to the same no-op with
// one stderr warning, so a down collector never stops serve from starting.
// The endpoint MUST be an OTLP/HTTP one (the serve module requests the
// http/protobuf protocol); otellog has no gRPC transport.
func newLogBridge(ctx context.Context, version string) *otellog.Logs {
	cfg := otellog.Config{
		Endpoint:    strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")),
		ServiceName: resolveLogServiceName(),
		Version:     version,
		Scope:       logScope,
	}
	logs, err := otellog.New(ctx, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pg-desk: OTel log exporter init failed (%v); logs will be no-op\n", err)
		cfg.Endpoint = ""
		logs, _ = otellog.New(ctx, cfg)
	}
	return logs
}

// resolveLogServiceName returns OTEL_SERVICE_NAME, else the service.name entry
// of OTEL_RESOURCE_ATTRIBUTES, else logServiceName.
func resolveLogServiceName() string {
	if v := strings.TrimSpace(os.Getenv("OTEL_SERVICE_NAME")); v != "" {
		return v
	}
	for _, kv := range strings.Split(os.Getenv("OTEL_RESOURCE_ATTRIBUTES"), ",") {
		k, v, ok := strings.Cut(kv, "=")
		if ok && strings.TrimSpace(k) == "service.name" && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return logServiceName
}
