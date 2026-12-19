// Package telemetry wires ccpool's OpenTelemetry export and holds ccpool's
// instrument catalog (metrics.go and the capacity_, counter_, gauge_ and
// recorder_ files).
//
// The provider setup is not ccpool's own: metrics go through
// x/otelsetup.Init (OTLP/HTTP push with delta temporality, bounded flush) and
// logs through x/otelsetup/otellog. This file only reads the OTEL_* env vars
// into those packages' Configs and exposes the resulting Meter and slog
// handler to the rest of ccpool.
//
// Safe-by-default: Init can never fail its caller, and no-ops entirely when
// OTEL_EXPORTER_OTLP_ENDPOINT is unset. On any construction error it logs one
// line to stderr and falls back to the no-op meter and log handler.
//
// OTLP PUSH (not scrape) is used deliberately: ccpool is a short-lived,
// per-invocation CLI with no resident process to host a scrape endpoint.
// Delta temporality keeps one process's increments from restarting a shared
// cumulative series at 0; the collector accumulates the deltas.
//
// service.name is HARDCODED to "ccpool" and is NEVER read from
// OTEL_SERVICE_NAME: ccpool is routinely invoked as a subprocess of
// pg-router-ccpool-handler, whose parent environment names another service.
// OTEL_EXPORTER_OTLP_ENDPOINT is read normally. The transport is OTLP/HTTP
// only, so the endpoint MUST be the collector's HTTP port.
package telemetry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/phillipgreenii/x/otelsetup"
	"github.com/phillipgreenii/x/otelsetup/otellog"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
)

// ShutdownTimeout bounds the final flush of a short-lived CLI. Callers pass a
// context with this timeout so a slow collector costs at most this long. It
// equals the bound otelsetup applies to ForceFlush and Shutdown.
const ShutdownTimeout = otelsetup.DefaultTimeout

// serviceNameValue is hardcoded: see the package doc.
const serviceNameValue = "ccpool"

// scopeName is the instrumentation scope name of the log bridge.
const scopeName = "github.com/phillipgreenii/ccpool"

var (
	// meter is the Meter Init installed (real or no-op). It starts as a no-op
	// so a caller reading it before Init runs still gets a usable, inert
	// Meter rather than nil.
	meter metric.Meter = metricnoop.NewMeterProvider().Meter(serviceNameValue)
	// logHandler is the OTLP log bridge Init installed; until then, and with
	// no endpoint configured, it drops every record.
	logHandler slog.Handler = slog.DiscardHandler
)

// Meter returns the metric.Meter Init most recently installed: the real
// OTLP-backed one once an endpoint is configured and construction succeeds,
// otherwise the OTel no-op Meter. Safe to call at any time, including before
// Init runs. The instrument catalog calls this to register its instruments.
func Meter() metric.Meter { return meter }

// NewSlogHandler returns the slog.Handler that exports records over OTLP (the
// otellog bridge Init built). Without a configured endpoint it drops records,
// so it is safe to include unconditionally.
func NewSlogHandler() slog.Handler { return logHandler }

// Init installs the Meter and the log handler from the environment and returns
// a shutdown that flushes both within the caller's context.
//
// Init never returns an error: with no endpoint, or when a signal fails to
// construct, that signal degrades to a no-op (one stderr warning on failure).
func Init(ctx context.Context) (shutdown func(context.Context) error) {
	meter = metricnoop.NewMeterProvider().Meter(serviceNameValue)
	logHandler = slog.DiscardHandler

	endpoint := strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"))
	if endpoint == "" {
		return func(context.Context) error { return nil }
	}

	var closers []func(context.Context) error

	tel, err := otelsetup.Init(ctx,
		otelsetup.Config{Endpoint: endpoint, ServiceName: serviceNameValue},
		otelsetup.WithHistogramBuckets(SessionDurationBuckets),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccpool: OTel metric exporter init failed (%v); metrics disabled\n", err)
	} else {
		meter = tel.Meter
		closers = append(closers, tel.Shutdown)
	}

	logs, err := otellog.New(ctx, otellog.Config{
		Endpoint:    endpoint,
		ServiceName: serviceNameValue,
		Scope:       scopeName,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccpool: OTel log exporter init failed (%v); logs will not be exported\n", err)
	} else {
		logHandler = logs.Handler
		closers = append(closers, logs.Shutdown)
	}

	return func(ctx context.Context) error {
		var errs []error
		for _, c := range closers {
			if err := c(ctx); err != nil {
				errs = append(errs, err)
			}
		}
		return errors.Join(errs...)
	}
}
