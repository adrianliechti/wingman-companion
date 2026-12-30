package local

import (
	"context"
	"encoding/binary"
	"errors"
	"iter"
	"slices"
	"testing"

	engine "github.com/adrianliechti/wingman-engine"
	"github.com/adrianliechti/wingman/pkg/provider"
)

func (e *fakeEngine) TranscribeStream(ctx context.Context, req engine.TranscribeRequest, chunks iter.Seq2[[]float32, error]) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		if chunks == nil {
			if len(req.Audio) != engine.TranscriptionSampleRate {
				yield("", engine.ErrInvalidRequest)
				return
			}
			if yield("turn", nil) {
				yield(" one", nil)
			}
			return
		}
		for range chunks {
			if !yield("live", ctx.Err()) {
				return
			}
		}
	}
}

func TestStreamingTranscriberCleanup(t *testing.T) {
	o := &fakeOpener{}
	m := NewManager(o.open)
	defer m.Close(t.Context())
	m.Sync(10, []Config{{Model: "vox", Task: "transcribe", StreamingTranscription: true}})
	lm, _ := m.Model("vox")
	ctx := t.Context()
	for _, in := range []provider.RealtimeInputOptions{
		{TurnDetection: &provider.RealtimeTurnDetection{Type: provider.RealtimeTurnDetectionServer}},
		{Transcription: &provider.RealtimeTranscription{Language: "de"}},
		{Audio: provider.RealtimeAudioFormat{SampleRate: 16000}},
	} {
		if session, err := lm.Connect(ctx, &provider.RealtimeOptions{Input: in}); err == nil {
			session.Close()
			t.Fatalf("accepted unsupported options: %#v", in)
		}
	}
	opts := lm.Defaults()
	session, err := lm.Connect(ctx, &opts)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if session.SendAudio(ctx, []byte{0}) == nil || o.count() != 0 {
		t.Fatal("loaded weights for invalid samples")
	}
	if err := session.SendAudio(ctx, make([]byte, 12)); err != nil {
		t.Fatal(err)
	}
	if e := <-session.Events(); e.Type != provider.RealtimeEventContentStarted {
		t.Fatal(e)
	}
	if e := <-session.Events(); e.Type != provider.RealtimeEventTextDelta || e.Text != "live" {
		t.Fatal(e)
	}
	if err := m.Unload("vox"); !errors.Is(err, ErrBusy) {
		t.Fatalf("active session: %v", err)
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	if err := session.SendAudio(ctx, make([]byte, 12)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := m.Unload("vox"); err != nil {
		t.Fatal(err)
	}
}

func TestPCMConverterPacketBoundaries(t *testing.T) {
	var data []byte
	for i := range 24001 {
		data = binary.LittleEndian.AppendUint16(data, uint16(i*73))
	}
	var ref pcmConverter
	want := append(ref.convert(data), ref.convert(nil)...)
	if len(want) != 16001 || want[0] != float32(73)/(3*32768) {
		t.Fatal(len(want), want[0])
	}
	for _, size := range []int{2, 4, 6, 278, 2048, 8190} {
		var p pcmConverter
		var got []float32
		for part := range slices.Chunk(data, size) {
			got = append(got, p.convert(part)...)
		}
		got = append(got, p.convert(nil)...)
		if !slices.Equal(got, want) {
			t.Fatalf("size=%d samples=%d", size, len(got))
		}
	}
}
