package settings

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCloudModelsAreIndependentOfDesktopJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "desktop.json")
	write := func(json string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(json), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	open := func() *Store {
		t.Helper()
		store, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		return store
	}

	// Ignore legacy selections, even before the first successful lookup.
	write(`{"engine":{"max_loaded":1},"providers":[{"type":"openai","token":"example-key","models":["manual"]}]}`)
	store := open()
	p := store.Get().Providers[0]
	if len(p.Models) != 0 {
		t.Fatalf("legacy selection exposed: %v", p.Models)
	}
	// The user edits the file while a lookup is pending. It should stay
	// byte-for-byte intact, even when there is no explicit provider ID.
	const edited = `{"engine":{"max_memory":60}, "providers":[{"type":"openai","token":"example-key"}]}`
	write(edited)
	ids := []string{"gpt-6-luna", "gpt-realtime-2.1"}
	if _, changed, err := store.UpdateModels(p, ids); err != nil || !changed {
		t.Fatalf("refresh: changed=%t err=%v", changed, err)
	}
	if string(read(path)) != edited {
		t.Fatal("background refresh overwrote a manual edit")
	}
	if bytes.Contains(read(store.modelsPath()), []byte("example-key")) {
		t.Fatal("API key in model cache")
	}
	reloaded := open().Get()
	if reloaded.Engine.MemoryPercent() != 60 || !slices.Equal(reloaded.Providers[0].Models, ids) {
		t.Fatal("provider without an ID lost its cached models")
	}

	write(`{"providers":[{"type":"openai","token":"new-key"}]}`)
	if len(open().Get().Providers[0].Models) != 0 {
		t.Fatal("a different key inherited cached models")
	}
	if _, err := store.Save(reloaded); err != nil {
		t.Fatal(err)
	}
	for _, unwanted := range []string{"models", "gpt-realtime", "max_loaded"} {
		if bytes.Contains(read(path), []byte(unwanted)) {
			t.Errorf("saved config contains %q", unwanted)
		}
	}
	if err := os.WriteFile(store.modelsPath(), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if len(open().Get().Providers[0].Models) != 0 {
		t.Fatal("corrupted cache used")
	}
}
