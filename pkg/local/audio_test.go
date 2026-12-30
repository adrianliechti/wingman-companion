package local

import (
	"context"
	"errors"
	"iter"
	"testing"
	"time"

	engine "github.com/adrianliechti/wingman-engine"
	"github.com/adrianliechti/wingman/pkg/provider"
)

func (e *fakeEngine) Synthesize(ctx context.Context, req engine.SpeechRequest) (engine.SpeechResult, error) {
	if e.gate != nil {
		select {
		case <-e.gate:
		case <-ctx.Done():
			return engine.SpeechResult{}, ctx.Err()
		}
	}
	if req.Input != "Hello" || req.Voice != "de_female" {
		return engine.SpeechResult{}, engine.ErrInvalidRequest
	}
	return engine.SpeechResult{Samples: []float32{0, .5}, SampleRate: engine.SpeechSampleRate}, nil
}

func (e *fakeEngine) SynthesizeStream(ctx context.Context, req engine.SpeechRequest) iter.Seq2[engine.SpeechResult, error] {
	return func(yield func(engine.SpeechResult, error) bool) {
		yield(e.Synthesize(ctx, req))
	}
}

func first[T any](seq iter.Seq2[*T, error]) (*T, error) {
	for item, err := range seq {
		return item, err
	}
	return nil, errors.New("no result")
}

func (e *fakeEngine) Transcribe(_ context.Context, req engine.TranscribeRequest) (engine.Transcription, error) {
	if len(req.Audio) != engine.TranscriptionSampleRate || req.Language != "de" || req.Prompt != "Zürich" || !req.Timestamps {
		return engine.Transcription{}, engine.ErrInvalidRequest
	}
	return engine.Transcription{Text: "Zürich", Language: "de", Duration: 1, Segments: []engine.TranscriptSegment{
		{Start: .1, End: .9, Text: "Zürich"},
	}}, nil
}

func TestSpeechModelsShareBudgetAndRespectCancellation(t *testing.T) {
	o := &fakeOpener{gate: make(chan struct{})}
	m := NewManager(o.open)
	defer m.Close(t.Context())
	voice := Config{
		Model: "voice", Task: "speech", Voices: []string{"casual_male", "de_female"}, MemoryBytes: 8, IdleTimeout: time.Minute,
		Options:     engine.Options{Backend: "cpu", Bits: 4, KVBits: 4, ExpertBits: 4, MTP: true, DFlash2: "draft", Context: 8192},
		AutoContext: func() int { return 32768 },
	}
	m.Sync(10, []Config{voice, {Model: "ears", Task: "transcribe", MemoryBytes: 4}})
	s, _ := m.Model("voice")
	tr, _ := m.Model("ears")
	if _, err := complete(t, m, "voice"); err == nil || o.count() != 0 {
		t.Fatal("voice model accepted chat")
	}
	// Invalid references must never open an engine or a path supplied as a voice.
	for _, ref := range []string{"file:///secret", "https://example.org/voice.wav", "data:audio/wav;base64,YWJj"} {
		if _, err := first(s.Synthesize(t.Context(), "Hello", &provider.SynthesizeOptions{Voice: ref})); provider.CodeFromError(err, 500) != 400 {
			t.Errorf("invalid reference %q: %v", ref, err)
		}
	}
	if o.count() != 0 {
		t.Fatal("loaded weights for an invalid reference")
	}
	opts := &provider.SynthesizeOptions{Voice: "de_female", Format: "pcm"}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := first(s.Synthesize(ctx, "Hello", opts))
		done <- err
	}()
	waitFor(t, "active speech request", func() bool { return m.Statuses()[0].Active == 1 })
	if err := m.Unload("voice"); !errors.Is(err, ErrBusy) {
		t.Fatal("unloaded an active voice")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("speech cancellation: %v", err)
	}
	close(o.gate)
	if got, err := first(s.Synthesize(t.Context(), "Hello", opts)); err != nil || len(got.Content) != 4 || got.ContentType != "audio/pcm" {
		t.Fatalf("PCM result: %+v %v", got, err)
	}
	if o.count() != 1 || o.opened[0].opts != (engine.Options{Backend: "cpu"}) || m.Statuses()[0].UnloadAt == nil {
		t.Fatalf("reused engine with wrong options or timeout: %+v", m.Statuses())
	}

	file := provider.File{Content: (engine.SpeechResult{Samples: make([]float32, 24000), SampleRate: 24000}).WAV()}
	result, err := first(tr.Transcribe(t.Context(), file, &provider.TranscribeOptions{Languages: []string{"de"}, Instructions: "Zürich", Timestamps: true}))
	if err != nil || result.Text != "Zürich" || result.Language != "de" || result.Duration != 1 ||
		len(result.Segments) != 1 || result.Segments[0].Start != .1 || result.Segments[0].End != .9 {
		t.Fatalf("transcription: %+v %v", result, err)
	}
	if !o.opened[0].closed.Load() || state(m, "voice") != StateUnloaded || state(m, "ears") != StateReady {
		t.Fatalf("speech budget: %+v", m.Statuses())
	}
}
