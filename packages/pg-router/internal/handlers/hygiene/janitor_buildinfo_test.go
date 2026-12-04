package hygiene

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

// INV-CCH-41: the build_info gauges, against the real serveJanitor.

// buildInfoFixture builds a janitor fixture whose launch config names only the
// origin probe state dir, and returns it with a slice to capture every gauge.
func buildInfoFixture(t *testing.T, roleNames ...string) (*janitorFixture, *[]gaugePoint) {
	t.Helper()
	var specs [][2]string
	for _, n := range roleNames {
		specs = append(specs, [2]string{n, ""})
	}
	f := newJanitorFixture(t, specs...)
	cfg, _ := json.Marshal(map[string]any{"originProbe": map[string]any{"stateDir": f.stateDir}})
	if err := os.WriteFile(f.cfgPath, cfg, 0o644); err != nil {
		t.Fatal(err)
	}
	return f, new([]gaugePoint)
}

func (f *janitorFixture) buildInfoPasses(pts *[]gaugePoint) janitorPasses {
	p := (&recorder{}).passes()
	p.emit = spyEmit(pts)
	p.ccpoolVersion = func(context.Context) (string, error) { return "0.0.0-abcd1234\n", nil }
	return p
}

func buildInfos(pts []gaugePoint) map[string]string {
	out := map[string]string{}
	for _, p := range pts {
		if p.name == gaugeBuildInfo {
			if p.value != 1 {
				out["bad-value"] = "x"
			}
			out[p.labels["component"]] = p.labels["version"]
		}
	}
	return out
}

func TestJanitor_buildInfoSeries(t *testing.T) {
	f, pts := buildInfoFixture(t, "a")
	if code, _ := f.run(f.buildInfoPasses(pts)); code != 0 {
		t.Fatalf("exit %d", code)
	}
	got := buildInfos(*pts)
	if got[buildInfoComponentHandler] != "dev" || got[buildInfoComponentCCPool] != "0.0.0-abcd1234" || len(got) != 2 {
		t.Errorf("build_info = %v, want handler dev (unstamped) and ccpool 0.0.0-abcd1234", got)
	}
}

func TestJanitor_buildInfoStampedHandlerVersion(t *testing.T) {
	f, pts := buildInfoFixture(t, "a")
	p := f.buildInfoPasses(pts)
	p.handlerVersion = "0.0.0-deadbeef"
	f.run(p)
	if got := buildInfos(*pts)[buildInfoComponentHandler]; got != "0.0.0-deadbeef" {
		t.Errorf("handler version = %q", got)
	}
}

func TestJanitor_buildInfoUnknownWhenCCPoolVersionFails(t *testing.T) {
	f, pts := buildInfoFixture(t, "a")
	p := f.buildInfoPasses(pts)
	p.ccpoolVersion = func(context.Context) (string, error) { return "", errors.New("boom") }
	if code, out := f.run(p); code != 0 || !strings.Contains(out, "outcome=completed") {
		t.Fatalf("exit %d out %q: a failed ccpool version must not fail the pass", code, out)
	}
	if got := buildInfos(*pts); got[buildInfoComponentCCPool] != "unknown" || got[buildInfoComponentHandler] != "dev" {
		t.Errorf("build_info = %v", got)
	}
}
