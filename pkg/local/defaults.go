package local

import (
	"path/filepath"
	"time"

	"github.com/adrianliechti/wingman-companion/pkg/settings"
	engine "github.com/adrianliechti/wingman-engine"
)

// DefaultIdleTimeout unloads idle models after five minutes.
const DefaultIdleTimeout = 300

// Use the GPU detected by this build, including CUDA Linux builds. A
// CPU-only build may be running on a machine that has a GPU.
func DefaultBackend() string {
	if gpu := SystemGPU(); gpu != nil {
		return gpu.Backend
	}
	return "cpu"
}

// DefaultLocal is shared by discovery, the model editor and reset. Saved
// providers bypass it, including an explicitly disabled assistant.
func DefaultLocal(f Found, budget int64) settings.Local {
	return f.defaults(SystemGPU(), budget)
}

func (f Found) defaults(gpu *GPU, budget int64) settings.Local {
	l := settings.Local{
		Model: f.SuggestedModel, Path: f.Path, Architecture: f.Architecture, Backend: "cpu",
	}
	if gpu != nil {
		l.Backend = gpu.Backend
	}
	if f.ImageGeneration {
		return l
	}
	l.IdleTimeout = DefaultIdleTimeout
	if f.sourceOnly() {
		return l
	}
	l.KVBits = 32
	if !f.FixedWeights() {
		l.Bits = 4
	}
	if gpu == nil || !f.Supported || len(f.Contexts) == 0 {
		return l
	}

	// Use the same headroom as the settings dialog. The entire KV cache
	// is allocated up front. Start within the engine's tested 128K window
	// instead of reserving up to a million tokens for interactive use.
	limit := min(budget, gpu.Memory)
	if limit <= 0 {
		return l
	}
	target := limit - min(2<<30, limit/10)
	switch f.Architecture {
	case "muse_glimmer":
		// The matching DFlash-2 assistant is optional. Keep at least a
		// normal chat window with FP32 KV before spending memory on it.
		if f.Assistant != "" && f.AssistantBytes > 0 {
			l.Assistant = f.Assistant
			if f.MemoryBytes(l, 32768) > target {
				l.Assistant = ""
			}
		}
	case "qwen4_moe":
		if gpu.Backend == "metal" && f.MemoryBytes(l, 131072) > target {
			// Prefer a smaller KV cache to giving up the long window.
			l.KVBits = 8
			if f.GroupSavings > 0 && f.MemoryBytes(l, 131072) > target {
				l.ExpertGroupSize = 64
			}
		}
	case "mistral5_nano":
		// The dense INT8 path retains the shipped MXFP4 experts.
		if gpu.Backend == "cuda" || f.MemoryBytes(l, 32768) > target {
			l.Bits = 8
		}
	default:
		return l
	}
	window := min(131072, f.AutoContext(l, target))
	if window != f.AutoContext(l, budget) {
		l.Context = window
	}
	return l
}

// Runtime resolves a copy of the saved options against the current checkpoint.
// Removing an assistant or switching devices must leave the base usable.
func (i *Inspection) Runtime(l settings.Local, linkTarget string, budget int64) Config {
	if i.FixedWeights() {
		l.Bits, l.ExpertBits, l.ExpertGroupSize = 0, 0, 0
	}
	gpu := l.Backend == "cuda" || l.Backend == "metal"
	if i == nil || !i.Routed || !gpu {
		l.ExpertCacheMiB = 0
	}
	l.MTP = l.MTP && gpu && i != nil && i.Predictor
	if l.Assistant != "" {
		if !gpu || i == nil || i.Architecture != "muse_glimmer" || l.MTP {
			l.Assistant = ""
		} else if filepath.Clean(l.Assistant) != filepath.Clean(i.Assistant) {
			// Older settings can point to a custom assistant outside the scan.
			override := *i
			override.Assistant, override.AssistantBytes = museAssistant(l.Assistant, readTextConfig(l.Path))
			i, l.Assistant = &override, override.Assistant
		}
	}
	context, memory := i.Estimate(l, budget)
	cfg := Config{
		Model: l.Model, Path: l.Path, LinkTarget: linkTarget, WeightLayout: i.WeightLayout(),
		Task: i.Task(), MemoryBytes: memory,
		Options: engine.Options{
			Backend: l.Backend, Bits: l.Bits,
			ExpertBits: l.ExpertBits, ExpertGroupSize: l.ExpertGroupSize,
			ExpertCacheBytes: l.ExpertCacheMiB << 20,
			KVBits:           l.KVBits, Context: context, MTP: l.MTP,
			// Leave DraftTokens unset. The engine chooses seven proposals
			// for a Muse tree on both Metal and CUDA.
			DFlash2: l.Assistant, DraftTree: l.Assistant != "",
		},
		IdleTimeout: time.Duration(l.IdleTimeout) * time.Second,
		AutoContext: func() int { return AutoContext(l, budget) },
	}
	if i != nil {
		cfg.Vision, cfg.Voices, cfg.StreamingTranscription = i.Vision, i.Voices, i.StreamingTranscription
	}
	return cfg
}
