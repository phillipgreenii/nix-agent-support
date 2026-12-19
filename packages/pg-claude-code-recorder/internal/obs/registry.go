package obs

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/phillipgreenii/x/otelsetup/otelprom"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	dto "github.com/prometheus/client_model/go"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// MetricPrefix is prepended to every exported series name.
const MetricPrefix = "pg_claude_code_recorder_"

// Registry is the recorder's metrics facade over OpenTelemetry instruments.
// Counters and histograms are synchronous instruments; gauges are observable
// instruments fed from a small value table, because a gauge is both set and
// adjusted (AddGauge) and read back by the daemon. The scrape is served by
// x/otelsetup/otelprom, configured so the exposed names, labels and types are
// exactly the ones the alert rules and dashboards read.
type Registry struct {
	// ctx is the context of every instrument call: the facade has no per-call
	// context, and a recording is never cancelled.
	ctx      context.Context
	prov     *otelprom.Provider
	meter    metric.Meter
	gatherer prometheus.Gatherer

	gmu         sync.Mutex // guards gauges; never held while an instrument is created
	mu          sync.Mutex // guards the rest
	counters    map[string]metric.Float64Counter
	hists       map[string]metric.Float64Histogram
	gaugeInst   map[string]bool
	gauges      map[string]map[string]*gaugeSeries // name -> series key -> series
	lastCounter map[string]float64                 // series key -> cumulative value for SetCounter
	bounds      map[string][]float64               // bucket bounds per histogram name
	zeroSets    map[string]map[string]map[string]string
	help        map[string]string
}

type gaugeSeries struct {
	attrs attribute.Set
	val   float64
}

// Histogram is a cumulative-bucket histogram.
type Histogram struct {
	Bounds  []float64
	Counts  []uint64 // len(Bounds)+1, last is +Inf
	Sum     float64
	Samples uint64
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	prov, err := otelprom.New(
		otelprom.WithoutScopeInfo(),
		otelprom.WithoutTargetInfo(),
		otelprom.WithoutUnits(),
		otelprom.WithoutCounterSuffixes(),
		otelprom.WithInstrumentBuckets(),
	)
	if err != nil {
		panic("obs: otelprom: " + err.Error())
	}
	r := &Registry{
		ctx:         context.Background(),
		prov:        prov,
		meter:       prov.Meter("pg-claude-code-recorder"),
		counters:    map[string]metric.Float64Counter{},
		hists:       map[string]metric.Float64Histogram{},
		gaugeInst:   map[string]bool{},
		gauges:      map[string]map[string]*gaugeSeries{},
		lastCounter: map[string]float64{},
		bounds:      map[string][]float64{},
		zeroSets:    map[string]map[string]map[string]string{},
		help:        map[string]string{},
	}
	r.gatherer = zeroGatherer{r: r, inner: prov.Registry}
	return r
}

// Handler serves the scrape in the Prometheus text format.
func (r *Registry) Handler() http.Handler {
	return promhttp.HandlerFor(r.gatherer, promhttp.HandlerOpts{})
}

// Gatherer returns the scrape source: the otelprom registry plus a zero
// series for every registered histogram that has had no observation.
func (r *Registry) Gatherer() prometheus.Gatherer { return r.gatherer }

func key(name string, labels map[string]string) string {
	if len(labels) == 0 {
		return name
	}
	ks := make([]string, 0, len(labels))
	for k := range labels {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	var b strings.Builder
	b.WriteString(name)
	b.WriteByte('{')
	for i, k := range ks {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(k + "=" + labels[k])
	}
	b.WriteByte('}')
	return b.String()
}

func attrSet(labels map[string]string) attribute.Set {
	kvs := make([]attribute.KeyValue, 0, len(labels))
	for k, v := range labels {
		kvs = append(kvs, attribute.String(k, v))
	}
	return attribute.NewSet(kvs...)
}

func (r *Registry) desc(name string) metric.InstrumentOption {
	return metric.WithDescription(r.help[name])
}

// counterLocked returns the counter instrument for name; r.mu is held.
func (r *Registry) counterLocked(name string) metric.Float64Counter {
	c, ok := r.counters[name]
	if !ok {
		c, _ = r.meter.Float64Counter(MetricPrefix+name, r.desc(name))
		r.counters[name] = c
	}
	return c
}

// Add increments a counter (registering the series at zero when v is 0).
func (r *Registry) Add(name string, labels map[string]string, v float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.addLocked(name, labels, v)
}

func (r *Registry) addLocked(name string, labels map[string]string, v float64) {
	if c := r.counterLocked(name); c != nil {
		c.Add(r.ctx, v, metric.WithAttributeSet(attrSet(labels)))
	}
	r.lastCounter[key(name, labels)] += v
}

// SetCounter sets a counter to the absolute value v, for a counter whose source
// is itself cumulative (process CPU, GC pause). A v below the current value is
// ignored so the counter never moves backwards.
func (r *Registry) SetCounter(name string, labels map[string]string, v float64) {
	k := key(name, labels)
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, ok := r.lastCounter[k]
	if ok && v <= cur {
		return
	}
	r.addLocked(name, labels, v-cur)
}

// ensureGauge creates the observable instrument of the gauge name once. It
// runs without gmu held: the collection holds the SDK's pipeline lock while it
// runs the callback, which takes gmu, and creating an instrument takes that
// same pipeline lock.
func (r *Registry) ensureGauge(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.gaugeInst[name] {
		return
	}
	r.gaugeInst[name] = true
	_, _ = r.meter.Float64ObservableGauge(MetricPrefix+name, r.desc(name),
		metric.WithFloat64Callback(func(_ context.Context, o metric.Float64Observer) error {
			r.gmu.Lock()
			defer r.gmu.Unlock()
			for _, s := range r.gauges[name] {
				o.Observe(s.val, metric.WithAttributeSet(s.attrs))
			}
			return nil
		}))
}

// updateGauge applies f to the series name{labels}, creating it at zero.
func (r *Registry) updateGauge(name string, labels map[string]string, f func(old float64) float64) {
	r.ensureGauge(name)
	r.gmu.Lock()
	defer r.gmu.Unlock()
	set := r.gauges[name]
	if set == nil {
		set = map[string]*gaugeSeries{}
		r.gauges[name] = set
	}
	k := key(name, labels)
	s := set[k]
	if s == nil {
		s = &gaugeSeries{attrs: attrSet(labels)}
		set[k] = s
	}
	s.val = f(s.val)
}

// Set sets a gauge.
func (r *Registry) Set(name string, labels map[string]string, v float64) {
	r.updateGauge(name, labels, func(float64) float64 { return v })
}

// AddGauge adds delta to a gauge (registering it at zero first when absent).
func (r *Registry) AddGauge(name string, labels map[string]string, delta float64) {
	r.updateGauge(name, labels, func(old float64) float64 { return old + delta })
}

// Gauge returns a gauge value and whether it was set.
func (r *Registry) Gauge(name string, labels map[string]string) (float64, bool) {
	r.gmu.Lock()
	defer r.gmu.Unlock()
	s := r.gauges[name][key(name, labels)]
	if s == nil {
		return 0, false
	}
	return s.val, true
}

// RegisterHist registers an unlabelled histogram with no samples (a no-op when
// it exists).
func (r *Registry) RegisterHist(name string, bounds []float64) {
	r.RegisterHistL(name, bounds, []map[string]string{nil})
}

// RegisterHistL registers the histogram name with the given bucket bounds and
// one empty series per label set (a nil or empty set is the unlabelled series).
// The scrape shows each registered series at zero until it is observed. Later
// ObserveL calls with a label set not listed here use the same bounds.
func (r *Registry) RegisterHistL(name string, bounds []float64, labelSets []map[string]string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.bounds[name]; !ok {
		r.bounds[name] = bounds
	}
	if r.zeroSets[name] == nil {
		r.zeroSets[name] = map[string]map[string]string{}
	}
	for _, ls := range labelSets {
		r.zeroSets[name][key(name, ls)] = ls
	}
}

// Help sets the one-line help text exported for the metric name. It takes
// effect for an instrument created after the call, so set it before the
// metric is first used.
func (r *Registry) Help(name, text string) {
	r.mu.Lock()
	r.help[name] = text
	r.mu.Unlock()
}

// Observe records v in the unlabelled histogram name; it is ObserveL(name, nil, v).
func (r *Registry) Observe(name string, v float64) {
	r.ObserveL(name, nil, v)
}

// ObserveL records v in the histogram series name{labels}, using the bounds the
// name was registered with and LagBuckets when it never was.
func (r *Registry) ObserveL(name string, labels map[string]string, v float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	h, ok := r.hists[name]
	if !ok {
		b, known := r.bounds[name]
		if !known {
			b = LagBuckets
			r.bounds[name] = b
		}
		h, _ = r.meter.Float64Histogram(MetricPrefix+name, r.desc(name), metric.WithExplicitBucketBoundaries(b...))
		r.hists[name] = h
	}
	if h != nil {
		h.Record(r.ctx, v, metric.WithAttributeSet(attrSet(labels)))
	}
}

// zeroGatherer adds, to what the otelprom registry gathers, a zero histogram
// for every registered series that has no observation yet (OpenTelemetry emits
// nothing for an instrument series that was never recorded).
type zeroGatherer struct {
	r     *Registry
	inner prometheus.Gatherer
}

func (z zeroGatherer) Gather() ([]*dto.MetricFamily, error) {
	mfs, err := z.inner.Gather()
	z.r.mu.Lock()
	type decl struct {
		name   string
		bounds []float64
		help   string
		sets   []map[string]string
	}
	var decls []decl
	for name, sets := range z.r.zeroSets {
		d := decl{name: name, bounds: z.r.bounds[name], help: z.r.help[name]}
		for _, ls := range sets {
			d.sets = append(d.sets, ls)
		}
		decls = append(decls, d)
	}
	z.r.mu.Unlock()

	byName := make(map[string]*dto.MetricFamily, len(mfs))
	for _, mf := range mfs {
		byName[mf.GetName()] = mf
	}
	for _, d := range decls {
		fq := MetricPrefix + d.name
		mf := byName[fq]
		if mf == nil && len(d.sets) == 0 {
			continue // bounds only: no series to show yet
		}
		if mf == nil {
			mf = &dto.MetricFamily{Name: &fq, Type: dto.MetricType_HISTOGRAM.Enum()}
			if d.help != "" {
				h := d.help
				mf.Help = &h
			}
			byName[fq] = mf
			mfs = append(mfs, mf)
		}
		for _, ls := range d.sets {
			if findMetric(mf, ls) != nil {
				continue
			}
			mf.Metric = append(mf.Metric, zeroHistogramMetric(ls, d.bounds))
		}
		sort.SliceStable(mf.Metric, func(i, j int) bool { return labelString(mf.Metric[i]) < labelString(mf.Metric[j]) })
	}
	for _, mf := range mfs {
		// A metric without help text has no # HELP line (the exporter would
		// otherwise write an empty one).
		if mf.Help != nil && *mf.Help == "" {
			mf.Help = nil
		}
	}
	sort.Slice(mfs, func(i, j int) bool { return mfs[i].GetName() < mfs[j].GetName() })
	return mfs, err
}

func labelString(m *dto.Metric) string {
	var b strings.Builder
	for _, lp := range m.GetLabel() {
		b.WriteString(lp.GetName() + "=" + lp.GetValue() + ",")
	}
	return b.String()
}

func zeroHistogramMetric(labels map[string]string, bounds []float64) *dto.Metric {
	m := &dto.Metric{}
	names := make([]string, 0, len(labels))
	for k := range labels {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		n, v := k, labels[k]
		m.Label = append(m.Label, &dto.LabelPair{Name: &n, Value: &v})
	}
	h := &dto.Histogram{SampleCount: new(uint64), SampleSum: new(float64)}
	for _, b := range bounds {
		ub, c := b, uint64(0)
		h.Bucket = append(h.Bucket, &dto.Bucket{UpperBound: &ub, CumulativeCount: &c})
	}
	m.Histogram = h
	return m
}

// findMetric returns the metric of mf whose label set equals labels, or nil.
func findMetric(mf *dto.MetricFamily, labels map[string]string) *dto.Metric {
	for _, m := range mf.GetMetric() {
		if len(m.GetLabel()) != len(labels) {
			continue
		}
		match := true
		for _, lp := range m.GetLabel() {
			if v, ok := labels[lp.GetName()]; !ok || v != lp.GetValue() {
				match = false
				break
			}
		}
		if match {
			return m
		}
	}
	return nil
}
