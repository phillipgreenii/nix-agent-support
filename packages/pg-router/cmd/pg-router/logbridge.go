package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/phillipgreenii/x/otelsetup/otellog"
)

// serviceName is the service.name pg-router's OTLP logs carry when neither
// OTEL_SERVICE_NAME nor OTEL_RESOURCE_ATTRIBUTES names one.
const serviceName = "pg-router"

// logBridge is the slog handler prepareRun fans the default logger out to
// (alongside stderr). It is a handler that drops every record until run()
// installs the real OTLP bridge, so a code path that never goes through
// main (tests) logs to stderr only.
var logBridge slog.Handler = slog.DiscardHandler

// newLogBridge builds the OTLP/HTTP log bridge from the standard OTEL_* env
// vars. otellog takes an explicit Config rather than reading the environment,
// so they are read here. With no OTEL_EXPORTER_OTLP_ENDPOINT the bridge is a
// no-op, and a bridge that fails to initialise degrades to the same no-op
// with one stderr warning, so a down collector never stops pg-router from
// starting.
func newLogBridge(ctx context.Context, version string) *otellog.Logs {
	cfg := otellog.Config{
		Endpoint:    strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")),
		ServiceName: resolveServiceName(),
		Version:     version,
		Scope:       "github.com/phillipgreenii/pg-router",
	}
	logs, err := otellog.New(ctx, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "pg-router: OTel log exporter init failed (%v); logs will be no-op\n", err)
		cfg.Endpoint = ""
		logs, _ = otellog.New(ctx, cfg)
	}
	return logs
}

// resolveServiceName returns OTEL_SERVICE_NAME, else the service.name entry
// of OTEL_RESOURCE_ATTRIBUTES, else serviceName.
func resolveServiceName() string {
	if v := strings.TrimSpace(os.Getenv("OTEL_SERVICE_NAME")); v != "" {
		return v
	}
	for _, kv := range strings.Split(os.Getenv("OTEL_RESOURCE_ATTRIBUTES"), ",") {
		k, v, ok := strings.Cut(kv, "=")
		if ok && strings.TrimSpace(k) == "service.name" && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return serviceName
}
