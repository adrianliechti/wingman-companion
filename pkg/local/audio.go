package local

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"os/exec"
	"slices"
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
		if err := lm.synthesize(ctx, input, opts, yield); err != nil {
			yield(nil, err)
		}
	}
}

func (lm *Model) synthesize(ctx context.Context, input string, opts *provider.SynthesizeOptions, yield func(*provider.Synthesis, error) bool) error {
	if lm.cfg.Task != "speech" {
		return provider.InvalidRequest(errors.New("model does not generate speech"))
	}
	if opts == nil {
		opts = &provider.SynthesizeOptions{}
	}
	if strings.TrimSpace(input) == "" {
		return provider.InvalidRequest(errors.New("speech input is required"))
	}
	if opts.Instructions != "" || opts.Speed != nil && *opts.Speed != 1 {
		return provider.InvalidRequest(errors.New("Voxtral supports normal speed and no extra instructions"))
	}
	voice := strings.ToLower(strings.TrimSpace(opts.Voice))
	if voice != "" && voice != "default" && !slices.Contains(lm.cfg.Voices, voice) {
		return provider.InvalidRequest(errors.New("choose a Voxtral preset voice or default"))
	}
	req := engine.SpeechRequest{Input: input, Voice: voice}
	format := opts.Format
	if format == "" {
		format = "wav"
	}
	mime := map[string]string{
		"wav": "audio/wav", "pcm": "audio/pcm", "mp3": "audio/mpeg",
		"aac": "audio/aac", "opus": "audio/ogg", "flac": "audio/flac",
	}[format]
	if mime == "" {
		return provider.InvalidRequest(fmt.Errorf("unsupported response_format %q", format))
	}
	var encoder *exec.Cmd
	if format != "wav" && format != "pcm" {
		if format == "aac" {
			format = "adts"
		}
		encoder = exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-f", "wav", "-i", "pipe:0", "-f", format, "pipe:1")
		if encoder.Err != nil {
			return provider.InvalidRequest(errors.New("compressed speech requires FFmpeg. Choose wav or pcm"))
		}
	}

	if err := lm.acquire(ctx); err != nil {
		return audioError(err)
	}
	defer lm.release()
	if format == "pcm" {
		for part, err := range lm.engine.SynthesizeStream(ctx, req) {
			if err != nil {
				return audioError(err)
			}
			if !yield(&provider.Synthesis{Model: lm.ID(), ContentType: mime, Content: part.PCM()}, nil) {
				break
			}
		}
		return nil
	}
	audio, err := lm.engine.Synthesize(ctx, req)
	if err != nil {
		return audioError(err)
	}
	result := &provider.Synthesis{Model: lm.ID(), ContentType: mime}
	if encoder != nil {
		encoder.Stdin = bytes.NewReader(audio.WAV())
		result.Content, err = encoder.Output()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return errors.New("FFmpeg could not encode speech. Choose wav or pcm")
		}
	} else {
		result.Content = audio.WAV()
	}
	yield(result, nil)
	return nil
}

func (lm *Model) Transcribe(ctx context.Context, file provider.File, opts *provider.TranscribeOptions) iter.Seq2[*provider.Transcription, error] {
	return func(yield func(*provider.Transcription, error) bool) {
		if err := lm.transcribe(ctx, file, opts, yield); err != nil {
			yield(nil, err)
		}
	}
}

func (lm *Model) transcribe(ctx context.Context, file provider.File, opts *provider.TranscribeOptions, yield func(*provider.Transcription, error) bool) error {
	if lm.cfg.Task != "transcribe" {
		return provider.InvalidRequest(errors.New("model does not transcribe audio"))
	}
	if opts == nil {
		opts = &provider.TranscribeOptions{}
	}
	if len(opts.Languages) > 1 || opts.Diarize || len(opts.Speakers) > 0 || len(opts.Keywords) > 0 ||
		opts.ChunkingStrategy != "" && opts.ChunkingStrategy != "auto" {
		return provider.InvalidRequest(errors.New("local transcription supports automatic chunking without diarization, keywords or multiple languages"))
	}
	if lm.cfg.StreamingTranscription && (opts.Instructions != "" || len(opts.Languages) == 1 && !strings.EqualFold(opts.Languages[0], "auto")) {
		return provider.InvalidRequest(errors.New("Voxtral uses automatic language detection and does not accept a prompt"))
	}
	samples, err := decodeRecording(ctx, file.Content)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return provider.InvalidRequest(err)
	}
	req := engine.TranscribeRequest{Audio: samples, Prompt: opts.Instructions, Timestamps: opts.Timestamps}
	if len(opts.Languages) == 1 {
		req.Language = opts.Languages[0]
	}

	if err := lm.acquire(ctx); err != nil {
		return audioError(err)
	}
	defer lm.release()
	if lm.cfg.StreamingTranscription && !req.Timestamps {
		duration := float64(len(samples)) / engine.TranscriptionSampleRate
		for text, err := range lm.engine.TranscribeStream(ctx, req, nil) {
			if err != nil {
				return audioError(err)
			}
			if !yield(&provider.Transcription{Model: lm.ID(), Text: text, Duration: duration}, nil) {
				return nil
			}
		}
		return nil
	}
	transcript, err := lm.engine.Transcribe(ctx, req)
	if err != nil {
		return audioError(err)
	}
	result := &provider.Transcription{
		Model: lm.ID(), Text: transcript.Text, Language: transcript.Language, Duration: transcript.Duration,
	}
	for i, s := range transcript.Segments {
		result.Segments = append(result.Segments, provider.TranscriptionSegment{
			ID: strconv.Itoa(i), Start: s.Start, End: s.End, Text: s.Text,
		})
	}
	yield(result, nil)
	return nil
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
