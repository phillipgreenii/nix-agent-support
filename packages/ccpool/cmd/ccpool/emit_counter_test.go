package main

import (
	"context"
	"errors"
	"net"
	"reflect"
	"sync"
	"testing"

	metricnoop "go.opentelemetry.io/otel/metric/noop"
	colmetrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/grpc"

	"github.com/phillipgreenii/ccpool/internal/telemetry"
)

type counterSpy struct {
	names  []string
	values []int64
	labels []map[string]string
	err    error
}

func (s *counterSpy) record(n string, v int64, l map[string]string) error {
	s.names = append(s.names, n)
	s.values = append(s.values, v)
	s.labels = append(s.labels, l)
	return s.err
}

func TestEmitCounter_recordsNameValueAndLabels(t *testing.T) {
	spy := &counterSpy{}
	code := emitCounter([]string{"--name", "x_total", "--label", "action=decide", "--label", "k=a=b", "--value", "3"}, spy.record, devNull(t))
	if code != 0 || len(spy.names) != 1 {
		t.Fatalf("code=%d calls=%d", code, len(spy.names))
	}
	if spy.names[0] != "x_total" || spy.values[0] != 3 {
		t.Errorf("got %q %v", spy.names[0], spy.values[0])
	}
	if want := map[string]string{"action": "decide", "k": "a=b"}; !reflect.DeepEqual(spy.labels[0], want) {
		t.Errorf("labels = %v, want %v", spy.labels[0], want)
	}
}

func TestEmitCounter_zeroIsAccepted(t *testing.T) {
	spy := &counterSpy{}
	if code := emitCounter([]string{"--name", "m", "--value", "0"}, spy.record, devNull(t)); code != 0 || len(spy.names) != 1 || spy.values[0] != 0 {
		t.Fatalf("code=%d values=%v", code, spy.values)
	}
}

func TestEmitCounter_usageErrorsExit2AndRecordNothing(t *testing.T) {
	for _, args := range [][]string{
		nil,
		{"--name", "m"},
		{"--value", "1"},
		{"--name", "m", "--value", "abc"},
		{"--name", "m", "--value", "-1"},
		{"--name", "m", "--value", "1.5"},
		{"--name", "m", "--value", "1e3"},
		{"--name", "m", "--value", "NaN"},
		{"--name", "m", "--value", "1", "--label", "nokv"},
		{"--name", "m", "--value", "1", "--label", "=v"},
		{"--bogus"},
	} {
		spy := &counterSpy{}
		if code := emitCounter(args, spy.record, devNull(t)); code != 2 || len(spy.names) != 0 {
			t.Errorf("args %q: code=%d calls=%d, want 2/0", args, code, len(spy.names))
		}
	}
}

func TestEmitCounter_recorderErrorIsNonZero(t *testing.T) {
	spy := &counterSpy{err: errors.New("boom")}
	if code := emitCounter([]string{"--name", "m", "--value", "1"}, spy.record, devNull(t)); code == 0 {
		t.Fatal("recorder error must not exit 0")
	}
}

func TestEmitCounter_pointsRecordEveryPointInOrder(t *testing.T) {
	spy := &counterSpy{}
	code := emitCounter([]string{
		"--point", `{"name":"a","value":1}`,
		"--point", `{"name":"b","value":25,"labels":{"role":"r"}}`,
	}, spy.record, devNull(t))
	if code != 0 || !reflect.DeepEqual(spy.names, []string{"a", "b"}) || !reflect.DeepEqual(spy.values, []int64{1, 25}) {
		t.Fatalf("code=%d names=%v values=%v", code, spy.names, spy.values)
	}
	if want := map[string]string{"role": "r"}; !reflect.DeepEqual(spy.labels[1], want) {
		t.Errorf("labels = %v, want %v", spy.labels[1], want)
	}
}

func TestEmitCounter_badPointsExit2AndRecordNothing(t *testing.T) {
	for _, args := range [][]string{
		{"--point", "notjson"},
		{"--point", `{"value":1}`},
		{"--point", `{"name":"a"}`},
		{"--point", `{"name":"a","value":-1}`},
		{"--point", `{"name":"a","value":1.5}`},
		{"--point", `{"name":"a","value":"abc"}`},
		{"--point", `{"name":"a","value":null}`},
		{"--point", `{"name":"a","value":1}`, "--name", "m", "--value", "1"},
		{"--point", `{"name":"a","value":1}`, "--point", "{"},
		{"--point", `{"name":"a","value":1}`, "--point", `{"name":"b","value":-2}`},
	} {
		spy := &counterSpy{}
		if code := emitCounter(args, spy.record, devNull(t)); code != 2 || len(spy.names) != 0 {
			t.Errorf("args %q: code=%d calls=%d, want 2/0", args, code, len(spy.names))
		}
	}
}

type countingReceiver struct {
	colmetrics.UnimplementedMetricsServiceServer
	mu   sync.Mutex
	reqs int
}

func (r *countingReceiver) Export(context.Context, *colmetrics.ExportMetricsServiceRequest) (*colmetrics.ExportMetricsServiceResponse, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reqs++
	return &colmetrics.ExportMetricsServiceResponse{}, nil
}

// TestRunEmitCounter_noEndpointIsSilentNoop: with no OTLP endpoint Init
// installs no-op providers, so the real recorder succeeds, exits 0 and
// exports nothing. A receiver is wired through the metrics-specific endpoint
// variable, which the exporter would honor if Init had built one, and must
// see no request.
func TestRunEmitCounter_noEndpointIsSilentNoop(t *testing.T) {
	lis, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rcv := &countingReceiver{}
	srv := grpc.NewServer()
	colmetrics.RegisterMetricsServiceServer(srv, rcv)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", "http://"+lis.Addr().String())
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "grpc")
	shutdown := telemetry.Init(t.Context())
	// Init with no endpoint leaves the package's no-op provider installed
	// (its default), so no later test inherits a real provider from here.
	t.Cleanup(func() { _ = shutdown(context.Background()) })
	if _, ok := telemetry.MeterProvider().(metricnoop.MeterProvider); !ok {
		t.Fatalf("provider = %T, want the no-op provider", telemetry.MeterProvider())
	}
	if code := runEmitCounter([]string{"--name", "ccpool_test_counter", "--label", "k=v", "--value", "3"}); code != 0 {
		t.Fatalf("exit = %d, want 0", code)
	}
	if code := runEmitCounter([]string{"--point", `{"name":"ccpool_test_counter","value":2}`}); code != 0 {
		t.Fatalf("point exit = %d, want 0", code)
	}
	if err := shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	rcv.mu.Lock()
	defer rcv.mu.Unlock()
	if rcv.reqs != 0 {
		t.Fatalf("receiver saw %d export requests, want 0", rcv.reqs)
	}
}
