package settings

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHomePaths(t *testing.T) {
	t.Setenv("WINGMAN_HOME", "/data/wingman")
	t.Setenv("WINGMAN_MODELS", "")

	if got := ModelsDir(); got != "/data/wingman/models" {
		t.Fatalf("models: %s", got)
	}
	if got, _ := DefaultPath(); got != "/data/wingman/desktop.json" {
		t.Fatalf("settings: %s", got)
	}

	t.Setenv("WINGMAN_HOME", "")
	home, _ := os.UserHomeDir()
	if got, _ := DefaultPath(); got != filepath.Join(home, ".wingman", "desktop.json") {
		t.Fatalf("default: %s", got)
	}
}
