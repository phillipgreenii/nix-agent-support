package handlerstate

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/phillipgreenii/pg-router/internal/handlers/config"
)

func TestDir_prefersConfiguredStateDir(t *testing.T) {
	cfg := config.Default()
	cfg.OriginProbe.StateDir = "/custom/state"
	if got := Dir(cfg); got != "/custom/state" {
		t.Errorf("Dir = %q, want /custom/state", got)
	}
}

func TestNewEventLog_opensEventsJSONLUnderStateDir(t *testing.T) {
	cfg := config.Default()
	cfg.OriginProbe.StateDir = t.TempDir()
	w := NewEventLog(cfg)
	if w == nil {
		t.Fatal("NewEventLog returned nil")
	}
	if err := w.Emit("info", "probe", "hello", nil); err != nil {
		t.Fatalf("Emit: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg.OriginProbe.StateDir, EventLogName)); err != nil {
		t.Errorf("event log file missing: %v", err)
	}
}

func TestNewEventLog_overrideEnvRedirectsEventLog(t *testing.T) {
	override := t.TempDir()
	configured := t.TempDir()
	t.Setenv("PG_ROUTER_HANDLER_STATE_DIR", override)
	cfg := config.Default()
	cfg.OriginProbe.StateDir = configured
	w := NewEventLog(cfg)
	if err := w.Emit("info", "probe", "hello", nil); err != nil {
		t.Fatalf("Emit: %v", err)
	}
	if _, err := os.Stat(filepath.Join(override, EventLogName)); err != nil {
		t.Errorf("event log missing under the override dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(configured, EventLogName)); err == nil {
		t.Errorf("event log written under the configured dir despite the override")
	}
}

func TestNewEventLog_defaultWithoutOverrideEnv(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("PG_ROUTER_HANDLER_STATE_DIR", "")
	t.Setenv("XDG_STATE_HOME", xdg)
	cfg := config.Default()
	cfg.OriginProbe.StateDir = ""
	w := NewEventLog(cfg)
	if err := w.Emit("info", "probe", "hello", nil); err != nil {
		t.Fatalf("Emit: %v", err)
	}
	if _, err := os.Stat(filepath.Join(xdg, "pg-router-ccpool-handler", EventLogName)); err != nil {
		t.Errorf("event log missing under the default dir: %v", err)
	}
}
