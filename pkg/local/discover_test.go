package local

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/adrianliechti/wingman-companion/pkg/settings"
)

func TestDisconnectedLinkRetainsSettingsWithoutServing(t *testing.T) {
	s := NewScanner(t.TempDir())
	target := t.TempDir()
	link := filepath.Join(s.Dir, "Linked")
	st := settings.Settings{Providers: []settings.Provider{
		{ID: "link", Type: settings.TypeLocal, Local: &settings.Local{Path: link, Model: "renamed"}},
		{ID: "external", Type: settings.TypeLocal, Local: &settings.Local{Path: filepath.Join(target, "other"), Model: "legacy"}},
		{ID: "cloud", Type: settings.TypeOpenAI},
	}}
	if err := os.WriteFile(filepath.Join(target, "config.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	check := func(connected bool) {
		t.Helper()
		active, external := s.Configured(st, s.Scan())
		p, ok := active.Provider("link")
		if ok != connected || (ok && p.Local.Model != "renamed") {
			t.Fatalf("connected %t, got %+v", connected, active.Providers)
		}
		if !slices.Equal(external, []string{"external"}) || len(st.Providers) != 3 {
			t.Fatalf("unexpected external providers %v or modified settings", external)
		}
		if _, ok := active.Provider("cloud"); !ok {
			t.Fatal("lost cloud provider")
		}
	}
	check(true)
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	check(false)
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	check(true)
}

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
	tiny, err := filepath.Abs(filepath.Join(settings.ModelsDir(), "tiny"))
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

func TestScannerRechecksDiffusersComponents(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Painting")
	if err := os.MkdirAll(filepath.Join(dir, "transformer"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "model_index.json"), []byte(`{"_class_name":"QwenImage21Pipeline"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s := NewScanner(root)
	got := s.Scan()
	if len(got) != 1 || got[0].Supported || got[0].Error == "" {
		t.Fatalf("expected an incomplete diffusion snapshot: %+v", got)
	}
	before := s.cache[dir].sig
	if err := os.WriteFile(filepath.Join(dir, "transformer", "config.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.Scan()
	if s.cache[dir].sig == before {
		t.Fatal("component added under model_index.json did not invalidate the cached inspection")
	}

	f := found("Painting", true)
	f.ImageGeneration = true
	f.Architecture = "QwenImage21Pipeline"
	if l := DefaultLocal(f, 0); l.Bits != 0 || l.IdleTimeout != 0 || l.Context != 0 {
		t.Fatalf("expected original weights and no text cache: %+v", l)
	}
}

func TestAssistantWithoutBaseIsNotAServedModel(t *testing.T) {
	dir := t.TempDir()
	assistant := filepath.Join(dir, "Muse-Glimmer-1.5-30B-INT4-assistant")
	if err := os.Mkdir(assistant, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assistant, "config.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := NewScanner(dir).Scan(); len(got) != 0 {
		t.Fatalf("standalone assistant: %+v", got)
	}
}

func TestScannerFindsSpeechCheckpoints(t *testing.T) {
	root := t.TempDir()
	for _, marker := range []struct{ dir, name, content string }{
		{"Speaker", "params.json", `{"model_type":"voxtral_tts"}`},
		{"Streaming", "config.json", `{"model_type":"voxtral_realtime"}`},
		{"Listener", "config.json", `{"model_type":"whisper"}`},
	} {
		dir := filepath.Join(root, marker.dir)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, marker.name), []byte(marker.content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The engine recognizes incomplete folders even when the user renamed
	// them. They become servable only after all required files are present.
	scan := NewScanner(root).Scan()
	if len(scan) != 3 || scan[0].Architecture != "whisper" || scan[1].Architecture != "voxtral_tts" || scan[2].Architecture != "voxtral_realtime" {
		t.Fatalf("detected checkpoints: %+v", scan)
	}
	if got := WithDiscovered(settings.Default(), scan); len(got.Providers) != 0 {
		t.Fatalf("serving an incomplete snapshot: %+v", got)
	}
}

func TestSourceDefaultsAndEstimates(t *testing.T) {
	for _, i := range []Inspection{{SpeechGeneration: true}, {Transcription: true}, {Embeddings: true}, {Reranking: true}} {
		i.Supported = true
		i.WeightBytes = map[int]int64{0: 123}
		l := DefaultLocal(Found{Inspection: i}, 0)
		if l.Bits != 0 || l.Context != 0 || l.IdleTimeout != DefaultIdleTimeout {
			t.Fatalf("defaults: %+v", l)
		}
		l.Bits, l.KVBits, l.Context = 4, 4, 8192 // legacy language model settings
		if context, bytes := i.Estimate(l, 100); context != 0 || bytes != 123 {
			t.Fatalf("estimated %d tokens, %d bytes", context, bytes)
		}
	}
}

func TestHubSnapshotRechecksLinkedBlobs(t *testing.T) {
	repo := t.TempDir()
	blob := filepath.Join(repo, "blobs", "weights")
	dir := filepath.Join(repo, "snapshots", "revision")
	for _, path := range []string{dir, filepath.Dir(blob)} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../blobs/weights", filepath.Join(dir, "model.safetensors")); err != nil {
		t.Skip(err)
	}
	missing, _ := folderSignature(dir)
	if err := os.WriteFile(blob, []byte("weights"), 0o600); err != nil {
		t.Fatal(err)
	}
	if complete, _ := folderSignature(dir); missing == complete {
		t.Fatal("missing Hub blob was restored without triggering discovery")
	}
}
