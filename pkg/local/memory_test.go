package local

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/adrianliechti/wingman-companion/pkg/settings"
)

// Muse Glimmer 1.5 30B INT4 as wingman-engine reports it: 39 of 52 layers
// use a 2,048-token sliding window.
func museLike() *Inspection {
	const perToken = 106496
	at := map[int]int64{32: 313524224, 8: 88178688, 4: 48988160}
	return &Inspection{
		Supported:    true,
		Bits:         []int{4},
		ContextLimit: 1048576,
		WeightBytes:  map[int]int64{4: 14367468544},
		Contexts:     contextSizes(1048576, at, perToken, 39.0/52),
	}
}

func TestContextSizesWindowed(t *testing.T) {
	i := museLike()

	if len(i.Contexts) != len(Contexts) {
		t.Fatalf("offered %d sizes", len(i.Contexts))
	}

	// Past the window only the 13 full-attention layers grow.
	var at128K ContextSize
	for _, c := range i.Contexts {
		if c.Tokens == 131072 {
			at128K = c
		}
	}
	want := int64(313524224) + (131072-4096)*26624
	if got := at128K.KVBytes[32]; got != want {
		t.Fatalf("FP32 KV at 128K = %d, want %d", got, want)
	}
	if at128K.KVBytes[8] >= at128K.KVBytes[32]/3 {
		t.Fatalf("INT8 KV at 128K = %d", at128K.KVBytes[8])
	}
}

func TestContextSizesFull(t *testing.T) {
	// Without sliding layers the cache grows by the full per-token size.
	sizes := contextSizes(262144, map[int]int64{32: 4096 * 1000}, 1000, 0)
	if last := sizes[len(sizes)-1]; last.Tokens != 262144 || last.KVBytes[32] != 262144*1000 {
		t.Fatalf("last = %+v", last)
	}

	// A limit between the standard sizes is offered too.
	sizes = contextSizes(40960, map[int]int64{32: 4096 * 1000}, 1000, 0)
	if last := sizes[len(sizes)-1]; len(sizes) != 4 || last.Tokens != 40960 {
		t.Fatalf("40960 = %+v", sizes)
	}

	// A small model offers its own limit.
	sizes = contextSizes(512, map[int]int64{32: 512 * 272}, 272, 0)
	if len(sizes) != 1 || sizes[0].Tokens != 512 || sizes[0].KVBytes[32] != 512*272 {
		t.Fatalf("tiny = %+v", sizes)
	}
}

func TestAutoContext(t *testing.T) {
	i := museLike()
	l := settings.Local{Bits: 4, KVBits: 32}

	tests := []struct {
		budget int64
		want   int
	}{
		{64e9, 1048576}, // up to the model's limit
		{25e9, 262144},
		{17e9, 65536},
		{14e9, 8192}, // nothing fits: the shortest
		{0, 32768},   // unknown memory
	}
	for _, tt := range tests {
		if got := i.AutoContext(l, tt.budget); got != tt.want {
			t.Errorf("budget %d: %d, want %d", tt.budget, got, tt.want)
		}
	}

	// A smaller KV cache buys a longer context.
	if got := i.AutoContext(settings.Local{Bits: 4, KVBits: 8}, 17e9); got != 262144 {
		t.Errorf("INT8 KV: %d", got)
	}
	if i.MemoryBytes(settings.Local{Bits: 4, KVBits: 32, Assistant: "x"}, 8192) != i.MemoryBytes(l, 8192) {
		t.Error("assistant without size changed the estimate")
	}
}

func TestWindowedShare(t *testing.T) {
	dir := t.TempDir()
	config := `{"text_config":{"layer_types":["sliding_attention","sliding_attention","sliding_attention","full_attention"]}}`
	os.WriteFile(filepath.Join(dir, "config.json"), []byte(config), 0o644)
	if got := readTextConfig(dir).windowedShare(); got != 0.75 {
		t.Fatalf("share = %v", got)
	}

	config = `{"layer_types":["linear_attention","linear_attention","linear_attention","full_attention"]}`
	os.WriteFile(filepath.Join(dir, "config.json"), []byte(config), 0o644)
	if got := readTextConfig(dir).windowedShare(); got != 0 {
		t.Fatalf("linear share = %v", got)
	}
}

func TestSystemMemory(t *testing.T) {
	m := SystemMemory(75)
	if m.Total <= 0 || m.Budget >= m.Total {
		t.Fatalf("memory = %+v", m)
	}
	if half := SystemMemory(50); half.Budget >= m.Budget {
		t.Fatalf("50%% budget %d is not below 75%% budget %d", half.Budget, m.Budget)
	}
}

func TestEstimateIncludesOptions(t *testing.T) {
	i := museLike()
	i.AssistantBytes = 1 << 30
	opts := settings.Local{Bits: 4, KVBits: 8, Assistant: "assistant"}
	tokens, bytes := i.Estimate(opts, 18e9)
	if tokens != i.AutoContext(opts, 18e9) || bytes != i.WeightBytes[4]+i.AssistantBytes+i.Contexts[5].KVBytes[8] || bytes > 18e9 {
		t.Fatalf("automatic estimate = %d tokens, %d bytes", tokens, bytes)
	}
	opts.Context = 8192
	if n, b := i.Estimate(opts, 18e9); n != 8192 || b != i.WeightBytes[4]+i.AssistantBytes+i.Contexts[0].KVBytes[8] {
		t.Fatalf("fixed estimate = %d tokens, %d bytes", n, b)
	}
	image := &Inspection{Supported: true, ImageGeneration: true, Bits: []int{0, 8, 4}, WeightBytes: map[int]int64{0: 32e9, 4: 22e9}}
	if n, b := image.Estimate(settings.Local{Backend: "metal", Bits: 4}, 40e9); n != 0 || b != 22e9 {
		t.Fatalf("image estimate = %d tokens, %d bytes", n, b)
	}
	if _, b := image.Estimate(settings.Local{Backend: "cpu", Bits: 4}, 40e9); b != 32e9 {
		t.Fatalf("CPU image estimate = %d", b)
	}
	if _, b := (*Inspection)(nil).Estimate(opts, 18e9); b != 0 {
		t.Fatalf("estimate without inspection = %d", b)
	}
}

func TestRoutedMemory(t *testing.T) {
	i := &Inspection{
		Supported: true, Bits: []int{4, 8, 0},
		WeightBytes: map[int]int64{4: 22175830528, 8: 39595037184, 0: 72685606392},
		Experts4:    map[int]int64{0: 25790000000, 4: 22175830528, 8: 23488909824}, GroupSavings: 2013265920,
		Contexts: []ContextSize{
			{Tokens: 32768, KVBytes: map[int]int64{32: 1320000000}},
			{Tokens: 65536, KVBytes: map[int]int64{32: 2640000000}},
		},
	}
	for _, tc := range []struct {
		opts    settings.Local
		weights int64
	}{
		{settings.Local{Bits: 4}, 22175830528},
		{settings.Local{Bits: 4, ExpertGroupSize: 64}, 20162564608},
		{settings.Local{Bits: 8, ExpertBits: 4}, 23488909824},
		{settings.Local{Bits: 8, ExpertBits: 4, ExpertGroupSize: 64}, 21475643904},
		{settings.Local{Bits: 4, ExpertBits: 8}, 22175830528 + 39595037184 - 23488909824},
		{settings.Local{Bits: 0, ExpertBits: 4}, 25790000000},
		{settings.Local{Bits: 0}, 72685606392},
	} {
		if got := i.MemoryBytes(tc.opts, 32768); got != tc.weights+1320000000 {
			t.Errorf("options %+v estimated %d", tc.opts, got)
		}
	}
	opt := settings.Local{Bits: 8, ExpertBits: 4}
	if n := i.AutoContext(opt, 25e9); n != 32768 {
		t.Fatal(n)
	}
	opt.ExpertGroupSize = 64
	if n := i.AutoContext(opt, 25e9); n != 65536 {
		t.Fatal(n)
	}
}
