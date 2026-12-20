package local

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/adrianliechti/wingman-desktop/pkg/settings"
)

func found(name string, supported bool) Found {
	return Found{
		Name: name,
		Inspection: Inspection{
			Path:           "/models/" + name,
			Supported:      supported,
			Architecture:   "qwen4_moe",
			SuggestedModel: SuggestModelID(name),
			Bits:           []int{4, 8, 0},
		},
	}
}

func TestWithDiscovered(t *testing.T) {
	s := settings.Settings{Providers: []settings.Provider{
		// Customized folder: served from the settings entry instead.
		{ID: "a", Type: settings.TypeLocal, Local: &settings.Local{Model: "custom", Path: "/models/Custom"}},
		// Disabled folder stays hidden.
		{ID: "b", Type: settings.TypeLocal, Disabled: true, Local: &settings.Local{Model: "off", Path: "/models/Off/"}},
		// A remote model with the same ID shadows a folder.
		{ID: "c", Type: settings.TypeOpenAI, Token: "x", Models: []string{"taken"}},
	}}

	got := WithDiscovered(s, []Found{
		found("Custom", true),
		found("Off", true),
		found("Taken", true),
		found("Broken", false),
		found("Qwen4-35B-A3B", true),
	})

	if len(got.Providers) != 4 {
		t.Fatalf("providers: %+v", got.Providers)
	}

	auto := got.Providers[3]
	if auto.ID != "auto-Qwen4-35B-A3B" || auto.Local.Model != "qwen4-35b-a3b" || auto.Local.Bits != 4 || auto.Local.IdleTimeout != 300 {
		t.Fatalf("auto provider: %+v %+v", auto, auto.Local)
	}

	check := settings.Settings{Server: settings.Server{Address: "127.0.0.1:1"}, Providers: []settings.Provider{auto}}
	check.Normalize()
	if err := check.Validate(); err != nil {
		t.Fatalf("auto provider invalid: %v", err)
	}

	// The input is not modified.
	if len(s.Providers) != 3 {
		t.Fatal("settings were modified")
	}
}

func TestScannerFindsModelFolders(t *testing.T) {
	tiny, err := filepath.Abs("../../../wingman-engine/models/tiny")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(tiny, "config.json")); err != nil {
		t.Skip("wingman-engine tiny fixture not available (task demo creates it)")
	}

	dir := t.TempDir()
	if err := os.Symlink(tiny, filepath.Join(dir, "Tiny-Model")); err != nil {
		t.Fatal(err)
	}
	// Assistants of a present model and folders without a config are skipped.
	os.MkdirAll(filepath.Join(dir, "Tiny-Model-assistant"), 0o755)
	os.WriteFile(filepath.Join(dir, "Tiny-Model-assistant", "config.json"), []byte("{}"), 0o644)
	os.MkdirAll(filepath.Join(dir, "empty"), 0o755)

	s := NewScanner(dir)
	result := s.Scan()

	if len(result) != 1 {
		t.Fatalf("found: %+v", result)
	}

	f := result[0]
	if !f.Supported || f.SuggestedModel != "tiny-model" || f.Architecture == "" {
		t.Fatalf("found: %+v", f)
	}

	// A second scan is served from the cache.
	if again := s.Scan(); len(again) != 1 || again[0].SuggestedModel != "tiny-model" {
		t.Fatalf("rescan: %+v", again)
	}
}
