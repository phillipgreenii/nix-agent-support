package main

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"

	"github.com/phillipgreenii/ccpool/internal/telemetry"
)

// counterRecorder adds to one counter: telemetry.RecordCounter in
// production, a spy in tests.
type counterRecorder func(name string, value int64, labels map[string]string) error

// nonNegativeIntRE is the only accepted value text: digits, no sign, no
// fraction, no exponent.
var nonNegativeIntRE = regexp.MustCompile(`^[0-9]+$`)

func parseCounterValue(s string) (int64, error) {
	if !nonNegativeIntRE.MatchString(s) {
		return 0, fmt.Errorf("not a non-negative integer")
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("not a non-negative integer: %v", err)
	}
	return v, nil
}

// parseCounterPoint decodes one --point JSON. The value is kept as raw JSON
// so that -1, 1.5, "abc" and null are all rejected by parseCounterValue.
func parseCounterPoint(s string) (emitPoint[int64], error) {
	var raw struct {
		Name   string            `json:"name"`
		Value  json.RawMessage   `json:"value"`
		Labels map[string]string `json:"labels"`
	}
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		return emitPoint[int64]{}, fmt.Errorf("point %q: %v", s, err)
	}
	if raw.Name == "" {
		return emitPoint[int64]{}, fmt.Errorf("point %q needs a name", s)
	}
	v, err := parseCounterValue(string(raw.Value))
	if err != nil {
		return emitPoint[int64]{}, fmt.Errorf("point %q: value %s: %v", s, raw.Value, err)
	}
	return emitPoint[int64]{Name: raw.Name, Value: v, Labels: raw.Labels}, nil
}

// runEmitCounter is `ccpool emit-counter --name N [--label k=v]... --value V`
// (or one or more --point JSON): the counter sibling of emit-gauge. Points of
// one name and label set sum into one delta data point; main()'s
// telemetry.Init/shutdown flushes it on exit, and with no
// OTEL_EXPORTER_OTLP_ENDPOINT it is a silent exit-0.
func runEmitCounter(args []string) int {
	return emitCounter(args, telemetry.RecordCounter, os.Stderr)
}

func emitCounter(args []string, record counterRecorder, stderr *os.File) int {
	return emitCommand[int64]{
		name:       "emit-counter",
		valueHelp:  "amount to add (non-negative integer)",
		parseValue: parseCounterValue,
		parsePoint: parseCounterPoint,
		record:     record,
	}.run(args, stderr)
}
