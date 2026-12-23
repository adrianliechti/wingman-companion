package local

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"os/exec"
	"strconv"
	"strings"

	engine "github.com/adrianliechti/wingman-engine"
	"github.com/adrianliechti/wingman/pkg/provider"
)

var _ provider.Synthesizer = (*Model)(nil)
var _ provider.Transcriber = (*Model)(nil)

// The engine owns inference and WAV conversion. Validate options and prepare
// input before reserving memory, so a bad request won't evict a chat model.
func (lm *Model) Synthesize(ctx context.Context, input string, opts *provider.SynthesizeOptions) iter.Seq2[*provider.Synthesis, error] {
	return func(yield func(*provider.Synthesis, error) bool) {
		result, err := lm.synthesize(ctx, input, opts)
		yield(result, err)
	}
}

func (lm *Model) synthesize(ctx context.Context, input string, opts *provider.SynthesizeOptions) (*provider.Synthesis, error) {
	if !lm.cfg.SpeechGeneration {
		return nil, provider.InvalidRequest(errors.New("model does not generate speech"))
	}
	if opts == nil {
		opts = &provider.SynthesizeOptions{}
	}
	if strings.TrimSpace(input) == "" {
		return nil, provider.InvalidRequest(errors.New("speech input is required"))
	}
	if opts.Instructions != "" || opts.Speed != nil && *opts.Speed != 1 {
		return nil, provider.InvalidRequest(errors.New("Chatterbox Turbo supports normal speed and no extra instructions"))
	}
	req := engine.SpeechRequest{Input: input, ModelSampling: true}
	if opts.Voice != "" && opts.Voice != "default" {
		// Never open paths or URLs supplied by a client.
		raw, ok := strings.CutPrefix(opts.Voice, "data:audio/wav;base64,")
		if !ok {
			return nil, provider.InvalidRequest(errors.New("voice must be default or a base64 WAV data URL"))
		}
		data, err := base64.StdEncoding.DecodeString(raw)
		if err != nil {
			return nil, provider.InvalidRequest(errors.New("invalid base64 voice reference"))
		}
		req.Reference, err = engine.DecodeWAV(data, engine.SpeechSampleRate, 60*engine.SpeechSampleRate)
		if err != nil {
			return nil, provider.InvalidRequest(err)
		}
	}
	format := opts.Format
	if format == "" {
		format = "wav"
	}
	mime := map[string]string{
		"wav": "audio/wav", "pcm": "audio/pcm", "mp3": "audio/mpeg",
		"aac": "audio/aac", "opus": "audio/ogg", "flac": "audio/flac",
	}[format]
	if mime == "" {
		return nil, provider.InvalidRequest(fmt.Errorf("unsupported response_format %q", format))
	}
	var encoder *exec.Cmd
	if format != "wav" && format != "pcm" {
		if format == "aac" {
			format = "adts"
		}
		encoder = exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-f", "wav", "-i", "pipe:0", "-f", format, "pipe:1")
		if encoder.Err != nil {
			return nil, provider.InvalidRequest(errors.New("compressed speech requires FFmpeg. Choose wav or pcm"))
		}
	}

	if err := lm.acquire(ctx); err != nil {
		return nil, audioError(err)
	}
	defer lm.release()
	audio, err := lm.engine.Synthesize(ctx, req)
	if err != nil {
		return nil, audioError(err)
	}
	if !audio.Watermarked {
		lm.warnWatermark.Do(func() {
			slog.Warn("generating speech without a Perth watermark", "model", lm.ID())
		})
	}
	result := &provider.Synthesis{Model: lm.ID(), ContentType: mime}
	switch {
	case encoder != nil:
		encoder.Stdin = bytes.NewReader(audio.WAV())
		result.Content, err = encoder.Output()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			return nil, errors.New("FFmpeg could not encode speech. Choose wav or pcm")
		}
	case format == "pcm":
		result.Content = audio.PCM()
	default:
		result.Content = audio.WAV()
	}
	return result, nil
}

func (lm *Model) Transcribe(ctx context.Context, file provider.File, opts *provider.TranscribeOptions) iter.Seq2[*provider.Transcription, error] {
	return func(yield func(*provider.Transcription, error) bool) {
		result, err := lm.transcribe(ctx, file, opts)
		yield(result, err)
	}
}

func (lm *Model) transcribe(ctx context.Context, file provider.File, opts *provider.TranscribeOptions) (*provider.Transcription, error) {
	if !lm.cfg.Transcription {
		return nil, provider.InvalidRequest(errors.New("model does not transcribe audio"))
	}
	if opts == nil {
		opts = &provider.TranscribeOptions{}
	}
	if len(opts.Languages) > 1 || opts.Diarize || len(opts.Speakers) > 0 || len(opts.Keywords) > 0 ||
		opts.ChunkingStrategy != "" && opts.ChunkingStrategy != "auto" {
		return nil, provider.InvalidRequest(errors.New("Whisper supports a single language, a prompt and automatic chunking without diarization"))
	}
	samples, err := decodeRecording(ctx, file.Content)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, provider.InvalidRequest(err)
	}
	req := engine.TranscribeRequest{Audio: samples, Prompt: opts.Instructions, Timestamps: opts.Timestamps}
	if len(opts.Languages) == 1 {
		req.Language = opts.Languages[0]
	}

	if err := lm.acquire(ctx); err != nil {
		return nil, audioError(err)
	}
	defer lm.release()
	transcript, err := lm.engine.Transcribe(ctx, req)
	if err != nil {
		return nil, audioError(err)
	}
	result := &provider.Transcription{
		Model: lm.ID(), Text: transcript.Text, Language: transcript.Language, Duration: transcript.Duration,
	}
	for i, s := range transcript.Segments {
		result.Segments = append(result.Segments, provider.TranscriptionSegment{
			ID: strconv.Itoa(i), Start: s.Start, End: s.End, Text: s.Text,
		})
	}
	return result, nil
}

func decodeRecording(ctx context.Context, data []byte) ([]float32, error) {
	const rate = engine.TranscriptionSampleRate
	const limit = 3600 * rate
	if len(data) == 0 {
		return nil, errors.New("empty audio file")
	}
	if !bytes.HasPrefix(data, []byte("RIFF")) {
		// Match wingman-engine's optional compressed input support. Decode
		// at most one hour plus a sample, with no file or network protocols.
		hz := strconv.Itoa(rate)
		cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-protocol_whitelist", "pipe",
			"-format_whitelist", "aac,flac,mp3,ogg,mov,matroska,webm,mp4,m4a,3gp,3g2,mj2",
			"-i", "pipe:0", "-map", "0:a:0", "-ac", "1", "-ar", hz,
			"-af", fmt.Sprintf("aresample=%d,atrim=end_sample=%d", rate, limit+1), "-f", "wav", "pipe:1")
		cmd.Stdin = bytes.NewReader(data)
		wav, err := cmd.Output()
		if err != nil {
			return nil, errors.New("choose a WAV file or install FFmpeg to decode compressed audio")
		}
		data = wav
	}
	return engine.DecodeWAV(data, rate, limit)
}

func audioError(err error) error {
	if errors.Is(err, engine.ErrInvalidRequest) {
		return provider.InvalidRequest(err)
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrRemoved) {
		return err
	}
	// Keep engine details, including local file paths, out of the HTTP API.
	slog.Error("local speech model failed", "error", err)
	return errors.New("local speech model failed. Check the model in General")
}
