package settle

// The Wake- and reconciliation-based counts tests moved to counts_fake_test.go,
// where they run over the fake world with no Store.

func gauge(e *env, name string, labels map[string]string) float64 {
	v, _ := e.obs.Reg.Gauge(name, labels)
	return v
}
