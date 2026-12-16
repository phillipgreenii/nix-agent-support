package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strconv"

	"github.com/phillipgreenii/ccpool/internal/telemetry"
)

// gaugeRecorder records one gauge point: telemetry.RecordGauge in
// production, a spy in tests.
type gaugeRecorder func(name string, value float64, labels map[string]string) error

func parseGaugeValue(s string) (float64, error) {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("not a finite number")
	}
	return v, nil
}

// parseGaugePoint decodes one --point JSON: a batch of points shares one
// process, one exporter dial and one flush.
func parseGaugePoint(s string) (emitPoint[float64], error) {
	var pt struct {
		Name   string            `json:"name"`
		Value  float64           `json:"value"`
		Labels map[string]string `json:"labels,omitempty"`
	}
	if err := json.Unmarshal([]byte(s), &pt); err != nil {
		return emitPoint[float64]{}, fmt.Errorf("point %q: %v", s, err)
	}
	if pt.Name == "" || math.IsNaN(pt.Value) || math.IsInf(pt.Value, 0) {
		return emitPoint[float64]{}, fmt.Errorf("point %q needs a name and a finite value", s)
	}
	return emitPoint[float64]{Name: pt.Name, Value: pt.Value, Labels: pt.Labels}, nil
}

// runEmitGauge is `ccpool emit-gauge --name N [--label k=v]... --value V`: a
// generic, handler-agnostic gauge emitter for short-lived callers (the
// pg-router ccpool handler execs it as it execs `capacity`). main()'s
// telemetry.Init/shutdown flushes the point on exit; with no
// OTEL_EXPORTER_OTLP_ENDPOINT the provider is a no-op and this is a silent
// exit-0 (bead pg2-fx5x0l.8).
func runEmitGauge(args []string) int {
	return emitGauge(args, telemetry.RecordGauge, os.Stderr)
}

func emitGauge(args []string, record gaugeRecorder, stderr *os.File) int {
	return emitCommand[float64]{
		name:       "emit-gauge",
		valueHelp:  "gauge value (float)",
		parseValue: parseGaugeValue,
		parsePoint: parseGaugePoint,
		record:     record,
	}.run(args, stderr)
}
