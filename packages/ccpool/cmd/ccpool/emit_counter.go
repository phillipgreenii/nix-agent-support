package main

import (
	"encoding/json"
	"flag"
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
		return 0, fmt.Errorf("value %q is not a non-negative integer", s)
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("value %q is not a non-negative integer: %v", s, err)
	}
	return v, nil
}

// counterPoint is one parsed --point.
type counterPoint struct {
	Name   string
	Value  int64
	Labels map[string]string
}

// counterPointFlags collects repeated --point JSON flags.
type counterPointFlags []counterPoint

func (p *counterPointFlags) String() string { return fmt.Sprint([]counterPoint(*p)) }

func (p *counterPointFlags) Set(s string) error {
	var raw struct {
		Name   string            `json:"name"`
		Value  json.RawMessage   `json:"value"`
		Labels map[string]string `json:"labels"`
	}
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		return fmt.Errorf("point %q: %v", s, err)
	}
	if raw.Name == "" {
		return fmt.Errorf("point %q needs a name", s)
	}
	v, err := parseCounterValue(string(raw.Value))
	if err != nil {
		return fmt.Errorf("point %q: %v", s, err)
	}
	*p = append(*p, counterPoint{Name: raw.Name, Value: v, Labels: raw.Labels})
	return nil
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
	fs := flag.NewFlagSet("emit-counter", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("name", "", "metric name (Prometheus identifier)")
	value := fs.String("value", "", "amount to add (non-negative integer)")
	labels := labelFlags{}
	fs.Var(labels, "label", "label key=value (repeatable)")
	var points counterPointFlags
	fs.Var(&points, "point", `batch point as JSON {"name":N,"value":V,"labels":{k:v}} (repeatable; replaces --name/--value)`)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if len(points) > 0 {
		if *name != "" || *value != "" {
			fmt.Fprintln(stderr, "emit-counter: --point cannot be combined with --name/--value")
			return 2
		}
		for _, pt := range points {
			if err := record(pt.Name, pt.Value, pt.Labels); err != nil {
				fmt.Fprintf(stderr, "emit-counter: %v\n", err)
				return 2
			}
		}
		return 0
	}
	if *name == "" || *value == "" {
		fmt.Fprintln(stderr, "emit-counter: --name and --value are required")
		return 2
	}
	v, err := parseCounterValue(*value)
	if err != nil {
		fmt.Fprintf(stderr, "emit-counter: invalid --value: %v\n", err)
		return 2
	}
	if err := record(*name, v, labels); err != nil {
		fmt.Fprintf(stderr, "emit-counter: %v\n", err)
		return 2
	}
	return 0
}
