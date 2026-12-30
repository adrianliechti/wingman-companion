package local

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"strings"
	"sync/atomic"
	"time"

	engine "github.com/adrianliechti/wingman-engine"
	"github.com/adrianliechti/wingman/pkg/provider"
)

// Wingman handles the OpenAI wire protocol. Voxtral accepts a continuous
// stream of samples until the client commits each utterance.
func (lm *Model) Defaults() provider.RealtimeOptions {
	return provider.RealtimeOptions{Input: provider.RealtimeInputOptions{
		Audio:         provider.RealtimeAudioFormat{Encoding: provider.RealtimeAudioPCM, SampleRate: 24000, SampleSize: 16, Channels: 1},
		TurnDetection: &provider.RealtimeTurnDetection{Type: provider.RealtimeTurnDetectionNone},
	}}
}

func (lm *Model) RealtimeCapabilities() provider.RealtimeCapabilities {
	return provider.RealtimeCapabilities{TranscriptionOnly: true, InputActivityEvents: true}
}

func (lm *Model) Connect(ctx context.Context, opts *provider.RealtimeOptions) (provider.RealtimeSession, error) {
	if lm.cfg.Task != "transcribe" || !lm.cfg.StreamingTranscription {
		return nil, provider.UnsupportedRealtimeOperation("streaming transcription")
	}
	if opts != nil {
		in := opts.Input
		a := in.Audio
		if (a.Encoding != "" && a.Encoding != provider.RealtimeAudioPCM) || (a.SampleRate != 0 && a.SampleRate != 24000) ||
			(a.SampleSize != 0 && a.SampleSize != 16) || a.Channels > 1 {
			return nil, errors.New("Voxtral expects 24 kHz mono PCM16")
		}
		if in.NoiseReduction != "" || (in.TurnDetection != nil && !in.TurnDetection.Disabled()) {
			return nil, errors.New("Voxtral requires manual audio commits without noise reduction")
		}
		if t := in.Transcription; t != nil && (t.Prompt != "" || len(t.Languages) != 0 ||
			(t.Language != "" && !strings.EqualFold(t.Language, "auto")) || t.Delay != "") {
			return nil, errors.New("Voxtral uses automatic language detection and its default delay without a prompt")
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &liveTranscription{
		ctx: ctx, cancel: cancel, done: make(chan struct{}),
		input: make(chan []byte, 256), events: make(chan provider.RealtimeEvent, 16),
	}
	go s.run(lm)
	return s, nil
}

type liveTranscription struct {
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	input   chan []byte // nil commits the current utterance
	pending atomic.Int64
	events  chan provider.RealtimeEvent
}

func (s *liveTranscription) Events() <-chan provider.RealtimeEvent { return s.events }

func (s *liveTranscription) Close() error {
	s.cancel()
	<-s.done
	return nil
}

func (s *liveTranscription) SendAudio(ctx context.Context, audio []byte) error {
	if len(audio) == 0 || len(audio)%2 != 0 {
		return errors.New("expected complete 16-bit audio samples")
	}
	return s.enqueue(ctx, audio)
}

func (s *liveTranscription) CommitAudio(ctx context.Context) error {
	return s.enqueue(ctx, nil)
}

// The same wire loop handles audio input and provider events. Never block
// it behind a slow model load or a client that isn't reading transcripts.
func (s *liveTranscription) enqueue(ctx context.Context, audio []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.ctx.Err(); err != nil {
		return err
	}
	n := int64(len(audio))
	if s.pending.Add(n) <= 15<<20 {
		select {
		case s.input <- bytes.Clone(audio):
			return nil
		default:
		}
	}
	s.pending.Add(-n)
	return errors.New("transcription input buffer full")
}

func (s *liveTranscription) emit(e provider.RealtimeEvent) bool {
	select {
	case <-s.ctx.Done():
		return false
	case s.events <- e:
		return true
	}
}

func (s *liveTranscription) run(lm *Model) {
	defer close(s.done)
	defer close(s.events)
	defer s.cancel()
	for {
		select {
		case <-s.ctx.Done():
			return
		case audio := <-s.input:
			if audio == nil {
				continue
			}
			if err := s.turn(lm, audio); err != nil {
				if s.ctx.Err() == nil {
					s.emit(provider.RealtimeEvent{Type: provider.RealtimeEventError, Err: err,
						Error: &provider.RealtimeError{Type: "server_error", Message: "Local transcription failed"}})
				}
				return
			}
		}
	}
}

func (s *liveTranscription) turn(lm *Model, first []byte) error {
	if err := lm.acquire(s.ctx); err != nil {
		return err
	}
	defer lm.release()

	item := "item_" + rand.Text()
	id := item + ":0"
	s.emit(provider.RealtimeEvent{Type: provider.RealtimeEventContentStarted, ItemID: item, ContentID: id, Role: provider.MessageRoleUser})
	var samples int64
	chunks := func(yield func([]float32, error) bool) {
		var pcm pcmConverter
		for audio := first; ; {
			s.pending.Add(-int64(len(audio)))
			samples += int64(len(audio)) / 2
			if audio == nil {
				s.emit(provider.RealtimeEvent{Type: provider.RealtimeEventInputCommitted, ItemID: item})
			}
			if block := pcm.convert(audio); len(block) != 0 && !yield(block, nil) {
				return
			}
			if audio == nil {
				return
			}
			select {
			case audio = <-s.input:
			case <-s.ctx.Done():
				return
			}
		}
	}
	var text strings.Builder
	for delta, err := range lm.engine.TranscribeStream(s.ctx, engine.TranscribeRequest{}, chunks) {
		if err != nil {
			return err
		}
		text.WriteString(delta)
		if !s.emit(provider.RealtimeEvent{Type: provider.RealtimeEventTextDelta, ContentID: id, Text: delta}) {
			return s.ctx.Err()
		}
	}
	duration := time.Duration(samples) * time.Second / 24000
	s.emit(provider.RealtimeEvent{Type: provider.RealtimeEventContentDone, ContentID: id, Text: text.String(),
		TranscriptionUsage: &provider.RealtimeTranscriptionUsage{AudioDuration: &duration}})
	return s.ctx.Err()
}

// Area-average 24 kHz PCM into 16 kHz samples. Carry the fractional frame
// across packet boundaries, including when clients send tiny audio events.
type pcmConverter struct {
	frame [3]float32
	n     int
}

func (p *pcmConverter) convert(data []byte) []float32 {
	const scale = 1.0 / 32768
	out := make([]float32, 0, len(data)/3+2)
	if data == nil && p.n > 0 {
		last := p.frame[0]
		if p.n == 2 {
			last = (2*last + p.frame[1]) / 3
		}
		p.n = 0
		return append(out, last)
	}
	for len(data) >= 2 {
		p.frame[p.n] = float32(int16(binary.LittleEndian.Uint16(data))) * scale
		data = data[2:]
		p.n++
		if p.n == 3 {
			a, b, c := p.frame[0], p.frame[1], p.frame[2]
			out = append(out, (2*a+b)/3, (b+2*c)/3)
			p.n = 0
		}
	}
	return out
}

func (*liveTranscription) Update(context.Context, *provider.RealtimeOptions) error {
	return provider.ErrRealtimeUnsupported
}
func (*liveTranscription) ClearAudio(context.Context) error { return provider.ErrRealtimeUnsupported }
func (*liveTranscription) SendMessage(context.Context, provider.Message) error {
	return provider.ErrRealtimeUnsupported
}
func (*liveTranscription) SendToolResult(context.Context, string, string) error {
	return provider.ErrRealtimeUnsupported
}
func (*liveTranscription) TruncateOutput(context.Context, string, time.Duration) error {
	return provider.ErrRealtimeUnsupported
}
func (*liveTranscription) DeleteItem(context.Context, string) error {
	return provider.ErrRealtimeUnsupported
}
func (*liveTranscription) Respond(context.Context, *provider.RealtimeResponseOptions) error {
	return provider.ErrRealtimeUnsupported
}
func (*liveTranscription) Interrupt(context.Context) error { return provider.ErrRealtimeUnsupported }
