package local

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	engine "github.com/adrianliechti/wingman-engine"
	"github.com/adrianliechti/wingman-engine/pkg/model/muse"
)

// Inspection describes a checkpoint folder before it is added.
type Inspection struct {
	Path string `json:"path"`

	Supported              bool     `json:"supported"`
	Reason                 string   `json:"reason,omitempty"`
	Architecture           string   `json:"architecture,omitempty"`
	Vision                 bool     `json:"vision,omitempty"`
	ImageGeneration        bool     `json:"image_generation,omitempty"`
	SpeechGeneration       bool     `json:"speech_generation,omitempty"`
	Transcription          bool     `json:"transcription,omitempty"`
	StreamingTranscription bool     `json:"streaming_transcription,omitempty"`
	SampleRate             int      `json:"sample_rate,omitempty"`
	Voices                 []string `json:"voices,omitempty"`
	Embeddings             bool     `json:"embeddings,omitempty"`
	Reranking              bool     `json:"reranking,omitempty"`
	Decisions              bool     `json:"decisions,omitempty"`
	Dimensions             int      `json:"dimensions,omitempty"`
	Video                  bool     `json:"video,omitempty"`
	Audio                  bool     `json:"audio,omitempty"`
	Tasks                  []string `json:"tasks,omitempty"`

	// Use the stored decoder size for fixed layouts. The lexical table stays on disk.
	Package       *engine.PackageInfo `json:"package,omitempty"`
	ModelOptNVFP4 bool                `json:"modelopt_nvfp4,omitempty"`
	PayloadBytes  int64               `json:"payload_bytes,omitempty"`
	TableBytes    int64               `json:"table_bytes,omitempty"`
	CanPack       bool                `json:"can_pack,omitempty"`
	Routed        bool                `json:"routed,omitempty"`
	// Decoder size by dense precision with INT4 routed experts, plus the
	// reduction from changing those experts to groups of 64.
	Experts4     map[int]int64 `json:"experts4,omitempty"`
	GroupSavings int64         `json:"group_savings,omitempty"`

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

	// Extra memory for speculative decoding. Muse includes its own KV ring.
	AssistantBytes int64 `json:"assistant_bytes,omitempty"`
	PredictorBytes int64 `json:"predictor_bytes,omitempty"`
}

var modelMarkers = []string{"config.json", "params.json", "model_index.json", "wingman.json"}

// Task uses the engine's operation names. Existing external chat entries
// may have no report until the user connects the drive.
func (i *Inspection) Task() string {
	switch {
	case i == nil:
		return "generate"
	case i.ImageGeneration:
		return "image"
	case i.SpeechGeneration:
		return "speech"
	case i.Transcription:
		return "transcribe"
	case i.Embeddings:
		return "embed"
	case i.Reranking:
		return "rerank"
	case i.Decisions:
		return "decide"
	default:
		return "generate"
	}
}

func (i *Inspection) sourceOnly() bool {
	return i.SpeechGeneration || i.Transcription || i.Embeddings || i.Reranking
}

func (i *Inspection) FixedWeights() bool {
	return i != nil && (i.Package != nil || i.ModelOptNVFP4)
}

// WeightLayout distinguishes fixed formats that use the same zero-valued
// engine options as an original checkpoint at source precision.
func (i *Inspection) WeightLayout() string {
	if !i.FixedWeights() {
		return ""
	}
	if i.Package != nil {
		return "package:" + i.Package.ID
	}
	return "nvfp4"
}

// Unavailable prevents a partial or retired checkpoint from being served
// as chat through a saved override, including one outside the scan root.
func (i *Inspection) Unavailable(architecture string) bool {
	if i != nil {
		if i.Supported {
			return false
		}
		if i.Architecture != "" {
			return true
		}
	}
	switch architecture {
	case "chatterbox_turbo", "whisper", "voxtral_tts", "voxtral_realtime", "mistral_contrastive",
		"JinaEmbeddingsV5OmniModel", "JinaForRanking", "JinaDecisionV1ForDecision", "QwenImage21Pipeline":
		return true
	}
	return false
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
		return nil, errors.New("choose a Hugging Face snapshot or a Wingman package folder")
	}

	report, err := engine.Inspect(dir)
	if err != nil {
		return nil, fmt.Errorf("inspect: %w", err)
	}

	i := &Inspection{
		Path:                   dir,
		Supported:              report.Supported,
		Reason:                 report.Reason,
		Architecture:           report.Architecture,
		Vision:                 report.Image,
		ImageGeneration:        report.ImageGeneration,
		SpeechGeneration:       report.SpeechGeneration,
		Transcription:          report.Transcription,
		StreamingTranscription: report.StreamingTranscription,
		SampleRate:             report.SampleRate,
		Voices:                 report.Voices,
		Embeddings:             report.Embeddings,
		Reranking:              report.Reranking,
		Decisions:              report.Decisions,
		Dimensions:             report.Dimensions,
		Audio:                  report.Audio,
		Video:                  report.Video,
		Tasks:                  report.Tasks,
		Package:                report.Package,
		ModelOptNVFP4:          report.ModelOptNVFP4,
		PayloadBytes:           report.SourceBytes,
		TableBytes:             report.DiskEmbeddingBytes,
		SuggestedModel:         SuggestModelID(filepath.Base(dir)),
		ContextLimit:           report.ContextLimit,
		Contexts:               []ContextSize{},
	}

	if i.sourceOnly() {
		// Audio and encoder models have no configurable decoder or KV cache.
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

	meta := readTextConfig(dir)
	i.Contexts = contextSizes(report.ContextLimit, map[int]int64{
		32: report.KVBytesAt4096,
		8:  report.KVBytesAt4096Int8,
		4:  report.KVBytesAt4096Int4,
	}, report.KVBytesPerToken, meta.windowedShare())
	i.Predictor = report.Architecture == "qwen4_moe" && meta.MTPLayers > 0
	i.Routed = report.Architecture == "qwen4_moe" || (report.Architecture == "gemma4" || report.Decisions) && meta.MoE
	if i.FixedWeights() {
		i.Bits = []int{0}
		i.WeightBytes = map[int]int64{0: report.StoredWeightBytes}
		return i, nil
	}
	switch report.Architecture {
	case "qwen4_moe", "gemma4", "JinaDecisionV1ForDecision":
		i.CanPack = report.Supported && !report.Decisions
		i.Bits = []int{4, 8, 0}
		if report.WeightBytes8Experts4 > 0 {
			i.Experts4 = map[int]int64{0: report.WeightBytesSourceExperts4, 4: report.WeightBytes4, 8: report.WeightBytes8Experts4}
			i.GroupSavings = report.WeightBytes4 - report.WeightBytes4ExpertGroup64
		}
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
		i.Assistant, i.AssistantBytes = museAssistant(dir+"-assistant", meta)
	default:
		i.Bits = []int{4, 8, 0}
	}

	return i, nil
}

// A matching name alone isn't enough to enable DFlash-2 automatically.
// Both Muse releases ship one indexed shard. Check its size and the target
// format without reading the weights. The engine validates tensors on open.
func museAssistant(dir string, target textConfig) (string, int64) {
	for _, name := range []string{"config.json", "model.safetensors.index.json", "model.safetensors"} {
		st, err := os.Stat(filepath.Join(dir, name))
		if err != nil || !st.Mode().IsRegular() || (name != "model.safetensors" && st.Size() > 4<<20) {
			return "", 0
		}
	}
	var draft struct {
		textConfig
		Architectures []string `json:"architectures"`
		TargetLayers  int      `json:"num_target_layers"`
		DFlash        struct {
			Block   int   `json:"block_size"`
			Targets []int `json:"target_layer_ids"`
		} `json:"dflash_config"`
	}
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil || json.Unmarshal(data, &draft) != nil ||
		!slices.Equal(draft.Architectures, []string{"DFlash2DraftModel"}) ||
		target.HeadDim != 128 || target.KVHeads <= 0 || target.Heads != 16*target.KVHeads ||
		(target.Quant.Method != "modelopt" && target.Quant.Method != "fractional_q4") ||
		draft.Quant.Method != target.Quant.Method || draft.TargetLayers != target.Layers ||
		draft.DFlash.Block != 16 || len(draft.DFlash.Targets) == 0 ||
		draft.Hidden != target.Hidden || target.Window <= 0 || draft.Window != target.Window || draft.HeadDim != 128 ||
		draft.Layers < 1 || draft.Layers > target.Layers || draft.KVHeads < 1 || draft.KVHeads > 512 {
		return "", 0
	}
	for i, layer := range draft.DFlash.Targets {
		if layer < 0 || layer >= target.Layers || (i > 0 && layer <= draft.DFlash.Targets[i-1]) {
			return "", 0
		}
	}
	var index struct {
		Metadata struct {
			Size int64 `json:"total_size"`
		} `json:"metadata"`
	}
	data, err = os.ReadFile(filepath.Join(dir, "model.safetensors.index.json"))
	if err != nil || json.Unmarshal(data, &index) != nil || index.Metadata.Size <= 0 {
		return "", 0
	}
	shard, err := os.Open(filepath.Join(dir, "model.safetensors"))
	if err != nil {
		return "", 0
	}
	defer shard.Close()
	weights, err := shard.Stat()
	var header uint64
	if err != nil || !weights.Mode().IsRegular() || weights.Size()-8 <= index.Metadata.Size ||
		binary.Read(shard, binary.LittleEndian, &header) != nil || header == 0 ||
		header != uint64(weights.Size()-index.Metadata.Size-8) {
		return "", 0
	}
	// Two FP32 buffers per layer. Use the larger CUDA ring for planning.
	cache := int64(draft.Window+muse.CUDABatch) * int64(draft.Layers*draft.KVHeads*draft.HeadDim*8)
	return dir, weights.Size() + cache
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
