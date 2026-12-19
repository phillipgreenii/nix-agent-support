// Package exporter serves the recorder's registry (an otelprom scrape) in the
// Prometheus text exposition format on GET /metrics, the same shape the other workspace
// daemons expose. Every series name carries the pg_claude_code_recorder_
// prefix; labels are the bounded ones the registry holds (source, type, reason,
// stage, kind, client), never a per-file or per-session label.
package exporter

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/prometheus/common/expfmt"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/obs"
)

// Prefix is prepended to every exported series name.
const Prefix = obs.MetricPrefix

// Render writes reg's scrape in the text exposition format, families sorted by
// name. A metric with help text gets a # HELP line before its # TYPE line.
func Render(w io.Writer, reg *obs.Registry) {
	mfs, _ := reg.Gatherer().Gather()
	enc := expfmt.NewEncoder(w, expfmt.NewFormat(expfmt.TypeTextPlain))
	for _, mf := range mfs {
		_ = enc.Encode(mf)
	}
}

// Handler serves GET /metrics from reg; refresh, when non-nil, runs before each
// scrape so gauges are current.
func Handler(reg *obs.Registry, refresh func()) http.Handler {
	mux := http.NewServeMux()
	scrape := reg.Handler()
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, req *http.Request) {
		if refresh != nil {
			refresh()
		}
		scrape.ServeHTTP(w, req)
	})
	return mux
}

// Server is a running exporter.
type Server struct {
	srv *http.Server
	ln  net.Listener
}

// Start listens on addr (host:port, loopback only) and serves reg.
func Start(ctx context.Context, addr string, reg *obs.Registry, refresh func()) (*Server, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("metrics address %q: %w", addr, err)
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, fmt.Errorf("metrics address %q: only a loopback host is accepted", addr)
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	s := &Server{srv: &http.Server{Handler: Handler(reg, refresh), ReadHeaderTimeout: 5 * time.Second}, ln: ln}
	go func() { _ = s.srv.Serve(ln) }()
	return s, nil
}

// Addr returns the bound address.
func (s *Server) Addr() string { return s.ln.Addr().String() }

// Close stops the exporter: a graceful Shutdown for up to a second, then a hard
// Close of whatever is still open. The wait runs inside ctx, so a cancelled ctx
// goes straight to the hard close.
func (s *Server) Close(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := s.srv.Shutdown(ctx); err != nil {
		// A scrape that outlived the grace window: drop its connection now, so
		// shutdown does not leave a connection goroutine behind.
		_ = s.srv.Close()
	}
}
