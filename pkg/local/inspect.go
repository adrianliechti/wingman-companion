package local

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	engine "github.com/adrianliechti/wingman-engine"
)

// Inspection describes a checkpoint folder before it is added.
type Inspection struct {
	Path string `json:"path"`

	Supported        bool   `json:"supported"`
	Reason           string `json:"reason,omitempty"`
	Architecture     string `json:"architecture,omitempty"`
	Vision           bool   `json:"vision,omitempty"`
	ImageGeneration  bool   `json:"image_generation,omitempty"`
	SpeechGeneration bool   `json:"speech_generation,omitempty"`
	Transcription    bool   `json:"transcription,omitempty"`
	SampleRate       int    `json:"sample_rate,omitempty"`
	Watermark        bool   `json:"watermark,omitempty"`

	// SuggestedModel is a model ID derived from the folder name.
	SuggestedModel string `json:"suggested_model"`

	// Assistant is a matching Muse DFlash-2 folder next to the model.
	Assistant string `json:"assistant,omitempty"`

	// Predictor reports whether the checkpoint supports the built-in MTP head.
	Predictor bool `json:"predictor"`

	// Allowed weight settings for the architecture, the engine default first.
	Bits []int `json:"bits"`

	ContextLimit int `json:"context_limit,omitempty"`

	// WeightBytes is the resident weight size by Bits option.
	WeightBytes map[int]int64 `json:"weight_bytes"`

	// Contexts are the offered context lengths with their KV cache size.
	Contexts []ContextSize `json:"contexts"`

	// AssistantBytes and PredictorBytes are the extra weights for
	// speculative decoding.
	AssistantBytes int64 `json:"assistant_bytes,omitempty"`
	PredictorBytes int64 `json:"predictor_bytes,omitempty"`
}

// Chatterbox has no top-level config. The engine recognizes its T3 weights.
var modelMarkers = []string{"config.json", "params.json", "model_index.json", "t3_turbo_v1.safetensors"}

// IncompleteSpeech identifies a saved speech model even if a partial copy
// no longer reports its capabilities. Other configured folders retain their
// existing load-on-demand behavior.
func (i *Inspection) IncompleteSpeech(architecture string) bool {
	if i != nil {
		if i.Supported {
			return false
		}
		if i.Architecture != "" {
			architecture = i.Architecture
		}
	}
	return architecture == "chatterbox_turbo" || architecture == "whisper"
}

// Inspect reads a checkpoint's headers without loading weights.
func Inspect(dir string) (*Inspection, error) {
	dir = filepath.Clean(strings.TrimSpace(dir))

	info, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("expected a folder")
	}

	if !slices.ContainsFunc(modelMarkers, func(name string) bool { return exists(filepath.Join(dir, name)) }) {
		return nil, errors.New("no model configuration found: choose a Hugging Face model folder")
	}

	report, err := engine.Inspect(dir)
	if err != nil {
		return nil, fmt.Errorf("inspect: %w", err)
	}

	i := &Inspection{
		Path:             dir,
		Supported:        report.Supported,
		Reason:           report.Reason,
		Architecture:     report.Architecture,
		Vision:           report.Image,
		ImageGeneration:  report.ImageGeneration,
		SpeechGeneration: report.SpeechGeneration,
		Transcription:    report.Transcription,
		SampleRate:       report.SampleRate,
		Watermark:        report.Watermark,
		SuggestedModel:   SuggestModelID(filepath.Base(dir)),
		ContextLimit:     report.ContextLimit,
		Contexts:         []ContextSize{},
	}

	if i.SpeechGeneration || i.Transcription {
		// Both speech engines have a fixed context and require source weights.
		i.Bits = []int{0}
		i.WeightBytes = map[int]int64{0: report.SourceBytes}
		return i, nil
	}

	i.WeightBytes = map[int]int64{
		// Source precision keeps an on-disk embedding table out of memory.
		0: report.SourceBytes - report.DiskEmbeddingBytes,
		4: report.WeightBytes4,
		8: report.WeightBytes8,
	}
	if report.ImageGeneration {
		// The GPU packs the BF16 diffusion matrices. Approximate their
		// footprint with one extra bit per weight for scales and offsets.
		// The text encoder and decoder retain source precision.
		diffusion := min(report.SourceBytes, filesSize(filepath.Join(dir, "transformer"), "*.safetensors"))
		for _, bits := range []int{4, 8} {
			i.WeightBytes[bits] = report.SourceBytes - diffusion + diffusion*int64(bits+1)/16
		}
		i.Bits = []int{0, 8, 4}
		return i, nil
	}

	i.Contexts = contextSizes(report.ContextLimit, map[int]int64{
		32: report.KVBytesAt4096,
		8:  report.KVBytesAt4096Int8,
		4:  report.KVBytesAt4096Int4,
	}, report.KVBytesPerToken, windowedShare(dir))
	switch report.Architecture {
	case "qwen4_moe":
		i.Predictor = true
		i.Bits = []int{4, 8, 0}
	case "mistral5_nano":
		// 4 keeps the shipped MXFP4/BF16 mix; 8 packs the dense layers.
		i.Predictor = true
		i.Bits = []int{4, 8}
	case "inkling2_loop":
		// Shipped NVFP4 and MXFP8 experts; MTP loads the DSpark predictor.
		i.Predictor = exists(filepath.Join(dir, "mtp.safetensors"))
		i.PredictorBytes = filesSize(dir, "mtp.safetensors")
		i.Bits = []int{4}
	case "muse_glimmer":
		i.Bits = []int{4}
		if a := dir + "-assistant"; exists(filepath.Join(a, "config.json")) {
			i.Assistant = a
			i.AssistantBytes = filesSize(a, "*.safetensors")
		}
	default:
		i.Bits = []int{4, 8, 0}
	}

	return i, nil
}

// SuggestModelID turns a folder name into a lowercase model ID.
func SuggestModelID(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '_':
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteRune('-')
			dash = true
		}
	}
	return strings.TrimRight(b.String(), "-")
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
