package local

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMuseTreeDefaults(t *testing.T) {
	f := Found{Inspection: *museLike()}
	f.Architecture = "muse_glimmer"
	f.Assistant, f.AssistantBytes = "/models/muse-assistant", 2<<30
	for _, backend := range []string{"metal", "cuda"} {
		gpu := &GPU{Backend: backend, Memory: 96 << 30}
		l := f.defaults(gpu, 96<<30)
		cfg := f.Runtime(l, "", 96<<30)
		if l.Assistant != f.Assistant || l.Context != 131072 || l.KVBits != 32 ||
			!cfg.Options.DraftTree || cfg.Options.DFlash2 != f.Assistant || cfg.Options.MTP || cfg.Options.DraftTokens != 0 {
			t.Fatalf("%s: %+v", backend, cfg.Options)
		}
		base := l
		base.Assistant = ""
		off := f.Runtime(base, "", 96<<30)
		if off.Options.DraftTree || off.Options.DFlash2 != "" || off.MemoryBytes+f.AssistantBytes != cfg.MemoryBytes {
			t.Fatalf("explicit opt-out or memory accounting: %+v", off)
		}
		if small := f.defaults(gpu, 17<<30); small.Assistant != "" {
			t.Fatalf("over budget: %+v", small)
		}
		if small := f.defaults(&GPU{Backend: backend, Memory: 17 << 30}, 96<<30); small.Assistant != "" {
			t.Fatalf("over GPU capacity: %+v", small)
		}
		l.Backend = "cpu"
		if c := f.Runtime(l, "", 96<<30); c.Options.DFlash2 != "" || c.Options.DraftTree {
			t.Fatal("CPU tree")
		}
	}
	if l := f.defaults(nil, 96<<30); l.Backend != "cpu" || l.Assistant != "" {
		t.Fatalf("CPU defaults: %+v", l)
	}
	f.Assistant = ""
	if l := f.defaults(&GPU{Backend: "metal", Memory: 96 << 30}, 96<<30); l.Assistant != "" {
		t.Fatal("missing assistant")
	}
}

func TestMuseRejectsMismatchedOrIncompleteAssistant(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Small analogue of the one-shard draft model published for both releases.
	config := `{"architectures":["DFlash2DraftModel"],"num_target_layers":52,"sliding_window":2048,"hidden_size":6656,"num_hidden_layers":5,"head_dim":128,"num_key_value_heads":8,"quantization_config":{"quant_method":"modelopt"},"dflash_config":{"block_size":16,"target_layer_ids":[1,13,25,37,49]}}`
	write("config.json", []byte(config))
	target := textConfig{Layers: 52, Window: 2048, Hidden: 6656, HeadDim: 128, Heads: 32, KVHeads: 2}
	target.Quant.Method = "modelopt"
	if path, _ := museAssistant(dir, target); path != "" {
		t.Fatal("missing weights")
	}
	write("model.safetensors.index.json", []byte(`{"metadata":{"total_size":5}}`))
	data := append(binary.LittleEndian.AppendUint64(nil, 2), []byte("{}abcde")...)
	write("model.safetensors", data[:len(data)-1])
	if path, _ := museAssistant(dir, target); path != "" {
		t.Fatal("truncated weights")
	}
	write("model.safetensors", data)
	if path, size := museAssistant(dir, target); path != dir || size <= int64(len(data)) {
		t.Fatalf("model and draft KV: %s %d", path, size)
	}
	write("config.json", []byte(strings.ReplaceAll(config, "37,49", "37,52")))
	if path, _ := museAssistant(dir, target); path != "" {
		t.Fatal("invalid target layer")
	}
	write("config.json", []byte(strings.ReplaceAll(config, "modelopt", "fractional_q4")))
	if path, _ := museAssistant(dir, target); path != "" {
		t.Fatal("mismatched precision")
	}
}

func TestDecoderDefaultsRespectAvailableLayouts(t *testing.T) {
	f := Found{Inspection: *museLike()}
	f.Architecture = "qwen4_moe"
	f.Routed = true
	f.Predictor = true
	f.Experts4 = map[int]int64{4: 22 << 30}
	f.GroupSavings = 2 << 30
	gpu := &GPU{Backend: "metal", Memory: 24 << 30}
	l := f.defaults(gpu, 48<<30)
	if l.KVBits != 8 || l.ExpertGroupSize != 64 || l.MTP || l.Bits != 4 {
		t.Fatalf("compact Qwen4: %+v", l)
	}
	f.ModelOptNVFP4 = true
	f.Bits = []int{0}
	f.Experts4 = nil
	f.WeightBytes = map[int]int64{0: 22 << 30}
	f.GroupSavings = 0
	if l := f.defaults(gpu, 48<<30); l.Bits != 0 || l.ExpertGroupSize != 0 || l.MTP {
		t.Fatalf("fixed layout: %+v", l)
	}
	f = Found{Inspection: *museLike()}
	f.Architecture = "mistral5_nano"
	f.Bits = []int{4, 8}
	f.WeightBytes = map[int]int64{4: 58 << 30, 8: 50 << 30}
	for _, test := range []struct {
		backend string
		memory  int64
		bits    int
	}{
		{"metal", 96 << 30, 4}, {"cuda", 96 << 30, 8}, {"metal", 56 << 30, 8},
	} {
		l := f.defaults(&GPU{Backend: test.backend, Memory: test.memory}, 96<<30)
		if l.Bits != test.bits {
			t.Errorf("%s: got %+v", test.backend, l)
		}
	}
}

func TestSpecialistFoldersAndNestedChanges(t *testing.T) {
	dir := t.TempDir()
	write := func(name string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("config.json")
	before, _ := folderSignature(dir)
	for _, file := range []string{"voice_embedding/en.pt", "adapters/retrieval/adapter_model.safetensors", "adapters/retrieval/adapter_config.json"} {
		write(file)
		after, _ := folderSignature(dir)
		if after == before {
			t.Fatalf("%s did not trigger a new scan", file)
		}
		before = after
	}
	var missing *Inspection
	for _, arch := range []string{"voxtral_tts", "voxtral_realtime", "chatterbox_turbo", "mistral_contrastive", "JinaForRanking", "JinaDecisionV1ForDecision", "JinaEmbeddingsV5OmniModel"} {
		if !missing.Unavailable(arch) || !(&Inspection{Architecture: arch}).Unavailable("") {
			t.Errorf("incomplete %s exposed as chat", arch)
		}
	}
}
