package activity

import (
	"context"
	"errors"
	"iter"

	"github.com/adrianliechti/wingman/pkg/provider"
)

// Observe the provider selected by the gateway. In particular, a transcription
// names its model in multipart data that the request logger shouldn't copy.
type audioModel struct {
	hub         *Hub
	model, name string
}

func observeAudio[T any](ctx context.Context, m audioModel, seq iter.Seq2[*T, error]) iter.Seq2[*T, error] {
	rec := fromContext(ctx)
	if rec == nil {
		return seq
	}
	m.hub.update(rec, func(r *Record) { r.Model, r.Provider = m.model, m.name })
	return func(yield func(*T, error) bool) {
		for chunk, err := range seq {
			// A streaming provider can fail after the HTTP 200 was sent.
			if err != nil && !errors.Is(err, context.Canceled) {
				m.hub.update(rec, func(r *Record) { r.Error = err.Error() })
			}
			if !yield(chunk, err) {
				return
			}
		}
	}
}

type synthesizer struct {
	audioModel
	next provider.Synthesizer
}

func (h *Hub) Synthesizer(model, name string, next provider.Synthesizer) provider.Synthesizer {
	return &synthesizer{audioModel{h, model, name}, next}
}

func (s *synthesizer) Synthesize(ctx context.Context, input string, opts *provider.SynthesizeOptions) iter.Seq2[*provider.Synthesis, error] {
	return observeAudio(ctx, s.audioModel, s.next.Synthesize(ctx, input, opts))
}

type transcriber struct {
	audioModel
	next provider.Transcriber
}

func (h *Hub) Transcriber(model, name string, next provider.Transcriber) provider.Transcriber {
	return &transcriber{audioModel{h, model, name}, next}
}

func (t *transcriber) Transcribe(ctx context.Context, input provider.File, opts *provider.TranscribeOptions) iter.Seq2[*provider.Transcription, error] {
	return observeAudio(ctx, t.audioModel, t.next.Transcribe(ctx, input, opts))
}
