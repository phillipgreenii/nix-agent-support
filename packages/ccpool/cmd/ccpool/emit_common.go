package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
)

// labelFlags collects repeated --label key=value flags.
type labelFlags map[string]string

func (l labelFlags) String() string { return fmt.Sprint(map[string]string(l)) }

func (l labelFlags) Set(s string) error {
	k, v, ok := strings.Cut(s, "=")
	if !ok || k == "" {
		return fmt.Errorf("label %q must be key=value", s)
	}
	l[k] = v
	return nil
}

// emitPoint is one metric point to record: a name, a value of the command's
// value type and labels.
type emitPoint[V any] struct {
	Name   string
	Value  V
	Labels map[string]string
}

// pointFlags collects repeated --point JSON flags, decoded by the command's
// own parse function.
type pointFlags[V any] struct {
	parse func(string) (emitPoint[V], error)
	pts   []emitPoint[V]
}

func (p *pointFlags[V]) String() string { return fmt.Sprint(p.pts) }

func (p *pointFlags[V]) Set(s string) error {
	pt, err := p.parse(s)
	if err != nil {
		return err
	}
	p.pts = append(p.pts, pt)
	return nil
}

// emitCommand is what differs between `emit-gauge` and `emit-counter`: the
// value type with its parsers, and the recorder. The flag shape, the --point
// batch handling and the exit codes are shared.
type emitCommand[V any] struct {
	name       string
	valueHelp  string
	parseValue func(string) (V, error)
	parsePoint func(string) (emitPoint[V], error)
	record     func(name string, value V, labels map[string]string) error
}

// run parses args and records every point. Every point is validated before
// any is recorded, so a bad point in a batch records nothing. Exit codes: 0
// ok, 2 usage error or recorder rejection.
func (c emitCommand[V]) run(args []string, stderr *os.File) int {
	fs := flag.NewFlagSet(c.name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("name", "", "metric name (Prometheus identifier)")
	value := fs.String("value", "", c.valueHelp)
	labels := labelFlags{}
	fs.Var(labels, "label", "label key=value (repeatable)")
	points := &pointFlags[V]{parse: c.parsePoint}
	fs.Var(points, "point", `batch point as JSON {"name":N,"value":V,"labels":{k:v}} (repeatable; replaces --name/--value)`)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if len(points.pts) > 0 {
		if *name != "" || *value != "" {
			fmt.Fprintf(stderr, "%s: --point cannot be combined with --name/--value\n", c.name)
			return 2
		}
		for _, pt := range points.pts {
			if err := c.record(pt.Name, pt.Value, pt.Labels); err != nil {
				fmt.Fprintf(stderr, "%s: %v\n", c.name, err)
				return 2
			}
		}
		return 0
	}
	if *name == "" || *value == "" {
		fmt.Fprintf(stderr, "%s: --name and --value are required\n", c.name)
		return 2
	}
	v, err := c.parseValue(*value)
	if err != nil {
		fmt.Fprintf(stderr, "%s: invalid --value %q: %v\n", c.name, *value, err)
		return 2
	}
	if err := c.record(*name, v, labels); err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", c.name, err)
		return 2
	}
	return 0
}
