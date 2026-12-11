// Package alertrules reads alert rule files of both formats the workspace
// carries: the Grafana provisioning format (apiVersion 1, groups[].rules[]
// with a uid and a data pipeline) and the native Prometheus and Loki rule file
// format (groups[].rules[] with an alert name, an expr and labels.rule_uid).
//
// It is for readers: tests and checks that look at another package's rules.
// It never writes a rule file.
package alertrules

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Engine names carried in Rule.Engine.
const (
	EngineGrafana    = "grafana"
	EnginePrometheus = "prometheus"
	EngineLoki       = "loki"
)

// Rule is one alert rule, read from either format. Rule may gain fields later;
// fields are never removed or renamed.
type Rule struct {
	UID, Title, Engine  string // Engine: "grafana", "prometheus", "loki"
	Group, Folder       string
	Interval, For       string            // as written
	KeepFiringFor       string            // keep_firing_for (native) or keepFiringFor (Grafana), as written
	Expr                string            // Grafana: model.expr of refId A; native: expr
	OtherExprs          map[string]string // Grafana: model.expr of the other refIds, by refId
	Threshold           *float64          // Grafana: evaluator.params[0] of refId C when present
	Labels, Annotations map[string]string
	NoDataState         string // Grafana only
	SourceFile          string
}

// Option adjusts ReadFile.
type Option func(*config)

type config struct{ engine string }

// WithEngine sets the engine of a native rule file ("loki"); a native file is
// "prometheus" unless the caller passes it. Grafana files are always "grafana".
func WithEngine(engine string) Option {
	return func(c *config) { c.engine = engine }
}

type file struct {
	DeleteRules []struct {
		UID string `yaml:"uid"`
	} `yaml:"deleteRules"`
	Groups []struct {
		Name     string    `yaml:"name"`
		Folder   string    `yaml:"folder"`
		Interval string    `yaml:"interval"`
		Rules    []rawRule `yaml:"rules"`
	} `yaml:"groups"`
}

type rawRule struct {
	// Grafana
	UID         string `yaml:"uid"`
	Title       string `yaml:"title"`
	NoDataState string `yaml:"noDataState"`
	Data        []struct {
		RefID string `yaml:"refId"`
		Model struct {
			Expr       string `yaml:"expr"`
			Conditions []struct {
				Evaluator struct {
					Params []float64 `yaml:"params"`
				} `yaml:"evaluator"`
			} `yaml:"conditions"`
		} `yaml:"model"`
	} `yaml:"data"`
	// Native
	Alert string `yaml:"alert"`
	Expr  string `yaml:"expr"`
	// Both
	For         string            `yaml:"for"`
	KeepNative  string            `yaml:"keep_firing_for"`
	KeepGrafana string            `yaml:"keepFiringFor"`
	Labels      map[string]string `yaml:"labels"`
	Annotations map[string]string `yaml:"annotations"`
}

func load(path string) (*file, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("alert rules %s: %w", path, err)
	}
	var f file
	if err := yaml.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("alert rules %s: not valid YAML: %w", path, err)
	}
	return &f, nil
}

// ReadFile reads every rule of one rule file, in file order. It detects the
// format: a rule with an alert key is native (its UID is labels.rule_uid), any
// other rule is Grafana and needs a uid. A file with deleteRules is a delete
// file and an error here (use ReadDeleteFile). Two readings of the same rule
// are equal by UID only.
func ReadFile(path string, opts ...Option) ([]Rule, error) {
	cfg := config{engine: EnginePrometheus}
	for _, o := range opts {
		o(&cfg)
	}
	f, err := load(path)
	if err != nil {
		return nil, err
	}
	// A delete file carries deleteRules and no groups. A file that carries both
	// (a rule file with retirement entries on top, as pg-router's alerts.yaml
	// does) is a rule file: its rules read here, its deleteRules through
	// ReadDeleteFile.
	if len(f.DeleteRules) > 0 && len(f.Groups) == 0 {
		return nil, fmt.Errorf("alert rules %s: a deleteRules file, read it with ReadDeleteFile", path)
	}
	var out []Rule
	for _, g := range f.Groups {
		for i, r := range g.Rules {
			rule := Rule{
				Group: g.Name, Folder: g.Folder, Interval: g.Interval, For: r.For, KeepFiringFor: firstNonEmpty(r.KeepNative, r.KeepGrafana),
				Labels: r.Labels, Annotations: r.Annotations, SourceFile: path,
			}
			if r.Alert != "" {
				rule.Engine = cfg.engine
				rule.UID = r.Labels["rule_uid"]
				rule.Title = r.Annotations["title"]
				rule.Expr = r.Expr
				rule.Folder = ""
			} else {
				rule.Engine = EngineGrafana
				rule.UID = r.UID
				rule.Title = r.Title
				rule.NoDataState = r.NoDataState
				rule.OtherExprs = map[string]string{}
				for _, d := range r.Data {
					if d.RefID == "A" {
						rule.Expr = d.Model.Expr
					} else if d.Model.Expr != "" {
						rule.OtherExprs[d.RefID] = d.Model.Expr
					}
					if d.RefID == "C" && len(d.Model.Conditions) > 0 && len(d.Model.Conditions[0].Evaluator.Params) > 0 {
						v := d.Model.Conditions[0].Evaluator.Params[0]
						rule.Threshold = &v
					}
				}
			}
			if rule.UID == "" {
				return nil, fmt.Errorf("alert rules %s: rule %d of group %q has no uid", path, i+1, g.Name)
			}
			out = append(out, rule)
		}
	}
	return out, nil
}

// ReadDeleteFile returns the deleteRules[].uid values of a delete file, in file
// order.
func ReadDeleteFile(path string) ([]string, error) {
	f, err := load(path)
	if err != nil {
		return nil, err
	}
	var out []string
	for i, d := range f.DeleteRules {
		if d.UID == "" {
			return nil, fmt.Errorf("alert rules %s: deleteRules entry %d has no uid", path, i+1)
		}
		out = append(out, d.UID)
	}
	return out, nil
}

// Find returns the rule with the given UID among rules, or false.
func Find(rules []Rule, uid string) (Rule, bool) {
	for _, r := range rules {
		if r.UID == uid {
			return r, true
		}
	}
	return Rule{}, false
}

// Equal reports whether two readings are the same rule: equal by UID only.
func Equal(a, b Rule) bool { return a.UID == b.UID }

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
