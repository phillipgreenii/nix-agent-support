package daemon

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/phillipgreenii/pg-router/internal/metrics"
	"github.com/phillipgreenii/pg-router/internal/roles"
)

// RolePoolInfo names each ccpool-backed role's own pool: poolDir's basename when
// the role sets one, else the router's CCPOOL_POOL basename; a role with no
// ccpool table (a command role) has no pair.
func TestRolePoolInfo(t *testing.T) {
	root := t.TempDir()
	rs := roles.RoleSet{
		{Name: "own", Config: map[string]any{"ccpool": map[string]any{"poolDir": filepath.Join(root, "custom-pool-a")}}},
		{Name: "tri-own", Config: map[string]any{"ccpool": map[string]any{"poolDir": filepath.Join(root, "custom-pool-b")}}},
		{Name: "tri-shared", Config: map[string]any{"CCPool": map[string]any{"other": "x"}}},
		{Name: "cmd", Config: map[string]any{"command": "x"}},
		{Name: "bare"},
	}
	got := RolePoolInfo(rs, filepath.Join(root, "shared-pool"))
	want := []metrics.RolePool{{Role: "own", Pool: "custom-pool-a"}, {Role: "tri-own", Pool: "custom-pool-b"}, {Role: "tri-shared", Pool: "shared-pool"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("RolePoolInfo = %v, want %v", got, want)
	}
	if got := RolePoolInfo(rs[2:3], ""); len(got) != 0 {
		t.Errorf("no default pool and no poolDir must yield no pair, got %v", got)
	}
}
