package activity

import (
	"context"
	"errors"
	"time"

	"github.com/adrianliechti/wingman/pkg/provider"
)

// Realtime observes the provider chosen by a session. Transcription clients
// select it in a session.update frame, after the HTTP upgrade.
func (h *Hub) Realtime(model, name string, next provider.Realtime) provider.Realtime {
	return &realtime{Realtime: next, hub: h, model: model, name: name}
}

type realtime struct {
	provider.Realtime
	hub         *Hub
	model, name string
}

func (p *realtime) Connect(ctx context.Context, opts *provider.RealtimeOptions) (provider.RealtimeSession, error) {
	rec := fromContext(ctx)
	if rec == nil {
		return p.Realtime.Connect(ctx, opts)
	}
	p.hub.update(rec, func(r *Record) { r.Model, r.Provider = p.model, p.name })
	start := time.Now()
	session, err := p.Realtime.Connect(ctx, opts)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			p.hub.update(rec, func(r *Record) { r.Error = "Could not connect to the realtime provider" })
		}
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &realtimeSession{RealtimeSession: session, events: make(chan provider.RealtimeEvent), cancel: cancel, done: make(chan struct{})}
	go p.relay(ctx, s, rec, start)
	return s, nil
}

func (p *realtime) relay(ctx context.Context, s *realtimeSession, rec *Record, start time.Time) {
	defer close(s.done)
	defer close(s.events)
	transcribing := p.RealtimeCapabilities().TranscriptionOnly
	input := s.RealtimeSession.Events()
	// Usage snapshots are cumulative within each response, including
	// when several responses overlap on the same connection.
	seen := make(map[string]provider.RealtimeUsage)
	first := true
	for {
		var e provider.RealtimeEvent
		var ok bool
		select {
		case <-ctx.Done():
			return
		case e, ok = <-input:
			if !ok {
				return
			}
		}

		usage := e.Usage
		if transcribing && e.Type == provider.RealtimeEventContentDone && e.TranscriptionUsage != nil {
			usage = e.TranscriptionUsage.Tokens
		}
		if usage != nil {
			prev := seen[e.ResponseID]
			in, out := max(0, usage.InputTokens-prev.InputTokens), max(0, usage.OutputTokens-prev.OutputTokens)
			if e.ResponseID != "" {
				seen[e.ResponseID] = provider.RealtimeUsage{InputTokens: prev.InputTokens + in, OutputTokens: prev.OutputTokens + out}
			}
			p.hub.update(rec, func(r *Record) {
				r.InputTokens += in
				r.OutputTokens += out
			})
		}
		switch e.Type {
		case provider.RealtimeEventResponseDone:
			delete(seen, e.ResponseID)
		case provider.RealtimeEventAudioDelta, provider.RealtimeEventTextDelta:
			if first {
				first = false
				p.hub.update(rec, func(r *Record) { r.FirstTokenMs = ms(time.Since(start)) })
			}
		case provider.RealtimeEventError, provider.RealtimeEventInputTranscriptionFailed:
			p.hub.update(rec, func(r *Record) {
				r.Error = "The realtime provider reported an error"
				if e.Error != nil && e.Error.Message != "" {
					r.Error = e.Error.Message
				}
			})
		}

		select {
		case s.events <- e:
		case <-ctx.Done():
			return
		}
	}
}

type realtimeSession struct {
	provider.RealtimeSession
	events chan provider.RealtimeEvent
	cancel context.CancelFunc
	done   chan struct{}
}

func (s *realtimeSession) Events() <-chan provider.RealtimeEvent { return s.events }

func (s *realtimeSession) Close() error {
	s.cancel()
	<-s.done
	return s.RealtimeSession.Close()
}
