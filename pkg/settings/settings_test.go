package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLegacyServerSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "desktop.json")
	const old = `{"server":{"address":"[::]:4321","token":"legacy-secret"},"providers":[{"type":"openai","token":"provider-secret","disabled":true}]}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s := store.Get()
	if s.Server.Address != "127.0.0.1:4321" {
		t.Fatalf("address = %q", s.Server.Address)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != old {
		t.Fatal("opening legacy settings modified the file")
	}

	if _, err := store.Save(s); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "legacy-secret") || strings.Contains(string(data), "[::]") {
		t.Fatal("saved obsolete gateway settings")
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got := reopened.Get()
	if got.Server.Address != s.Server.Address || len(got.Providers) != 1 || got.Providers[0].Token != "provider-secret" || !got.Providers[0].Disabled {
		t.Fatal("lost the port, account credentials or disabled state")
	}
}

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
