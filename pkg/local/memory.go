package local

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"github.com/adrianliechti/wingman-companion/pkg/settings"
)

// Contexts are the context lengths offered for local models, besides the
// model's own limit.
var Contexts = []int{8192, 16384, 32768, 65536, 131072, 262144, 524288, 1048576}

// Memory reports this computer's physical memory and the share local models
// may use.
type Memory struct {
	Total  int64 `json:"total"`
	Budget int64 `json:"budget"`
}

// GPU describes the device used by the compiled engine. Memory is Metal's
// recommended working set or CUDA device zero's capacity, never free RAM.
type GPU struct {
	Backend string `json:"backend"`
	Name    string `json:"name,omitempty"`
	Memory  int64  `json:"memory,omitempty"`
}

// Query hardware only when the desktop asks, without opening a model.
var SystemGPU = sync.OnceValue(probeGPU)

// SystemMemory reports physical memory and the given percent of it as the
// budget.
func SystemMemory(percent int) Memory {
	total := physicalMemory()
	return Memory{Total: total, Budget: total / 100 * int64(percent)}
}

// ContextSize is one offered context length and the KV cache it reserves
// by KV bits (32, 8, 4). The engine allocates the whole cache at load.
type ContextSize struct {
	Tokens  int           `json:"tokens"`
	KVBytes map[int]int64 `json:"kv_bytes"`
}

// MemoryBytes estimates weights, KV cache and draft model for the options at
// a context length. It covers what wingman-engine reports and excludes
// activations and device overhead.
func (i *Inspection) MemoryBytes(l settings.Local, tokens int) int64 {
	if i.sourceOnly() {
		return i.WeightBytes[0]
	}
	if i.ImageGeneration && l.Backend == "cpu" {
		l.Bits = 0
	}
	bytes := i.WeightBytes[l.Bits]
	if bytes == 0 && len(i.Bits) > 0 {
		bytes = i.WeightBytes[i.Bits[0]]
	}
	if mixed := i.Experts4[l.Bits]; mixed > 0 {
		switch {
		case l.ExpertBits == 4 || l.ExpertBits == 0 && l.Bits == 4:
			bytes = mixed
			if l.ExpertGroupSize == 64 {
				bytes -= i.GroupSavings
			}
		case l.ExpertBits == 8:
			bytes = mixed + i.WeightBytes[8] - i.Experts4[8]
		}
	}
	if bytes <= 0 {
		return 0
	}
	if i.ImageGeneration {
		return bytes
	}
	if n := len(i.Contexts); n > 0 {
		tokens = min(tokens, i.Contexts[n-1].Tokens)
	}
	for _, c := range i.Contexts {
		if c.Tokens >= tokens {
			bytes += c.KVBytes[kvBits(l.KVBits)]
			break
		}
	}
	if l.Assistant != "" {
		bytes += i.AssistantBytes
	}
	if l.MTP {
		bytes += i.PredictorBytes
	}
	return bytes
}

// Estimate resolves a model's context and memory together, so the reservation
// matches the options used by the engine, including an automatic context.
func (i *Inspection) Estimate(l settings.Local, budget int64) (int, int64) {
	if i == nil || !i.Supported {
		return l.Context, 0
	}
	if i.sourceOnly() {
		return 0, i.WeightBytes[0]
	}
	context := l.Context
	if context == 0 {
		context = i.AutoContext(l, budget)
	}
	return context, i.MemoryBytes(l, context)
}

// AutoContext is the longest offered context, up to the model's limit, whose
// memory fits the budget, or the shortest when none does.
func (i *Inspection) AutoContext(l settings.Local, budget int64) int {
	if len(i.Contexts) == 0 {
		return 0
	}
	best := i.Contexts[0].Tokens
	for _, c := range i.Contexts {
		if budget <= 0 {
			// Unknown memory: a moderate default.
			if c.Tokens <= 32768 {
				best = c.Tokens
			}
			continue
		}
		if i.MemoryBytes(l, c.Tokens) <= budget {
			best = c.Tokens
		}
	}
	return best
}

// AutoContext inspects a model folder and picks its automatic context
// length for a memory budget. Zero leaves the choice to the engine.
func AutoContext(l settings.Local, budget int64) int {
	i, err := Inspect(l.Path)
	if err != nil || !i.Supported {
		return 0
	}
	return i.AutoContext(l, budget)
}

func kvBits(bits int) int {
	if bits == 8 || bits == 4 {
		return bits
	}
	return 32
}

// contextSizes builds the offered context lengths from the engine's KV
// estimate at 4,096 tokens (or the model limit, if smaller) and its bytes per
// token. Past the sliding window only full-attention layers grow, so growth
// leaves out the windowed share of the per-token bytes.
func contextSizes(limit int, at map[int]int64, perToken int64, windowed float64) []ContextSize {
	base := at[32]
	if base == 0 || limit <= 0 {
		return nil
	}
	baseTokens := min(limit, 4096)

	growth := perToken
	if hidden := int64(baseTokens)*perToken - base; hidden > 0 && windowed > 0 &&
		float64(hidden) < float64(baseTokens)*windowed*float64(perToken) {
		growth = int64(float64(perToken) * (1 - windowed))
	}

	var tokens []int
	for _, n := range Contexts {
		if n < limit {
			tokens = append(tokens, n)
		}
	}
	tokens = append(tokens, limit)

	sizes := make([]ContextSize, 0, len(tokens))
	for _, n := range tokens {
		var fp32 float64
		if n <= baseTokens {
			fp32 = float64(base) * float64(n) / float64(baseTokens)
		} else {
			fp32 = float64(base) + float64(n-baseTokens)*float64(growth)
		}

		kv := map[int]int64{}
		for _, bits := range []int{32, 8, 4} {
			if at[bits] > 0 {
				kv[bits] = int64(fp32 * float64(at[bits]) / float64(base))
			}
		}
		sizes = append(sizes, ContextSize{Tokens: n, KVBytes: kv})
	}
	return sizes
}

type textConfig struct {
	LayerTypes []string `json:"layer_types"`
	MTPLayers  int      `json:"mtp_num_hidden_layers"`
	MoE        bool     `json:"enable_moe_block"`
	HeadDim    int      `json:"head_dim"`
	Heads      int      `json:"num_attention_heads"`
	KVHeads    int      `json:"num_key_value_heads"`
	Hidden     int      `json:"hidden_size"`
	Layers     int      `json:"num_hidden_layers"`
	Window     int      `json:"sliding_window"`
	Quant      struct {
		Method string `json:"quant_method"`
	} `json:"quantization_config"`
}

func readTextConfig(dir string) textConfig {
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		return textConfig{}
	}
	var c struct {
		textConfig
		TextConfig *textConfig `json:"text_config"`
	}
	if json.Unmarshal(data, &c) != nil {
		return textConfig{}
	}
	if c.TextConfig != nil && len(c.TextConfig.LayerTypes) > 0 {
		c.TextConfig.Quant = c.Quant
		return *c.TextConfig
	}
	return c.textConfig
}

// Linear-attention layers keep no KV cache and are not counted.
func (c textConfig) windowedShare() float64 {
	var sliding, full int
	for _, t := range c.LayerTypes {
		switch t {
		case "sliding_attention":
			sliding++
		case "full_attention":
			full++
		}
	}
	if sliding+full == 0 {
		return 0
	}
	return float64(sliding) / float64(sliding+full)
}

// filesSize sums the safetensors files in a folder.
func filesSize(dir string, pattern string) int64 {
	matches, _ := filepath.Glob(filepath.Join(dir, pattern))
	var total int64
	for _, m := range matches {
		if info, err := os.Stat(m); err == nil {
			total += info.Size()
		}
	}
	return total
}
