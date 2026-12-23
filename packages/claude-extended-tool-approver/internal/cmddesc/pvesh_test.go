package cmddesc

import "testing"

func TestPveshReadAPIPath(t *testing.T) {
	ok := []string{"/nodes", "nodes", "/version", "/cluster/status", "/cluster/resources", "/nodes/pve3", "/nodes/pve-3/status", "/nodes/pve3/tasks", "/nodes/pve3/qemu", "/nodes/pve3/storage"}
	bad := []string{"", "/", "/nodes/", "/access/ticket", "/access/users", "/cluster/config", "/cluster", "/nodes/pve3/qemu/100/config", "/nodes/pve3/network", "/nodes/../access/users", "/nodes/-x/status", "/nodes/pve3/status/", "/nodes/$X/status", "/nodes/*", "//nodes", "/version/x"}
	for _, p := range ok {
		if !pveshReadAPIPath(p) {
			t.Errorf("%q must be accepted", p)
		}
	}
	for _, p := range bad {
		if pveshReadAPIPath(p) {
			t.Errorf("%q must be refused", p)
		}
	}
}
