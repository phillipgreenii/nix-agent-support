package obs

import (
	"strings"

	dto "github.com/prometheus/client_model/go"
)

// The helpers below read the registry back through the scrape source. They
// exist for tests and diagnostics; the daemon's own read-backs use Gauge,
// which reads the gauge value table directly.

// families gathers the scrape source and indexes the families by name without
// the metric prefix.
func (r *Registry) families() map[string]*dto.MetricFamily {
	mfs, _ := r.gatherer.Gather()
	out := make(map[string]*dto.MetricFamily, len(mfs))
	for _, mf := range mfs {
		out[strings.TrimPrefix(mf.GetName(), MetricPrefix)] = mf
	}
	return out
}

// Counter returns a counter value and whether the series exists.
func (r *Registry) Counter(name string, labels map[string]string) (float64, bool) {
	mf := r.families()[name]
	if mf == nil || mf.GetType() != dto.MetricType_COUNTER {
		return 0, false
	}
	m := findMetric(mf, labels)
	if m == nil {
		return 0, false
	}
	return m.GetCounter().GetValue(), true
}

// Hist returns a copy of the unlabelled histogram name, or nil.
func (r *Registry) Hist(name string) *Histogram { return r.HistL(name, nil) }

// HistL returns a copy of the histogram series name{labels}, or nil.
func (r *Registry) HistL(name string, labels map[string]string) *Histogram {
	mf := r.families()[name]
	if mf == nil {
		return nil
	}
	m := findMetric(mf, labels)
	if m == nil {
		return nil
	}
	return histFromMetric(m)
}

func histFromMetric(m *dto.Metric) *Histogram {
	h := m.GetHistogram()
	out := &Histogram{Sum: h.GetSampleSum(), Samples: h.GetSampleCount()}
	var prev uint64
	for _, b := range h.GetBucket() {
		out.Bounds = append(out.Bounds, b.GetUpperBound())
		out.Counts = append(out.Counts, b.GetCumulativeCount()-prev)
		prev = b.GetCumulativeCount()
	}
	out.Counts = append(out.Counts, h.GetSampleCount()-prev)
	return out
}

// HelpTexts returns a copy of the help texts keyed by metric name.
func (r *Registry) HelpTexts() map[string]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]string, len(r.help))
	for k, v := range r.help {
		out[k] = v
	}
	return out
}

// Snapshot returns copies of every counter, gauge and histogram, keyed by
// "name" or "name{k=v,...}".
func (r *Registry) Snapshot() (counters, gauges map[string]float64, hists map[string]*Histogram) {
	counters = map[string]float64{}
	gauges = map[string]float64{}
	hists = map[string]*Histogram{}
	for name, mf := range r.families() {
		for _, m := range mf.GetMetric() {
			labels := map[string]string{}
			for _, lp := range m.GetLabel() {
				labels[lp.GetName()] = lp.GetValue()
			}
			k := key(name, labels)
			switch mf.GetType() {
			case dto.MetricType_COUNTER:
				counters[k] = m.GetCounter().GetValue()
			case dto.MetricType_GAUGE:
				gauges[k] = m.GetGauge().GetValue()
			case dto.MetricType_HISTOGRAM:
				hists[k] = histFromMetric(m)
			}
		}
	}
	return counters, gauges, hists
}
