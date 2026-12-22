package activity

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/adrianliechti/wingman/pkg/provider"
)

type testRealtime struct {
	provider.Realtime
	events chan provider.RealtimeEvent
}

func (p testRealtime) RealtimeCapabilities() provider.RealtimeCapabilities {
	return provider.RealtimeCapabilities{}
}

func (p testRealtime) Connect(context.Context, *provider.RealtimeOptions) (provider.RealtimeSession, error) {
	return testSession{events: p.events}, nil
}

type testSession struct {
	provider.RealtimeSession
	events chan provider.RealtimeEvent
}

func (s testSession) Events() <-chan provider.RealtimeEvent { return s.events }
func (s testSession) Close() error                          { return nil }

func TestRealtimeActivity(t *testing.T) {
	h := New(10)
	events := []provider.RealtimeEvent{
		{Type: provider.RealtimeEventAudioDelta, Audio: []byte{1, 2}},
		{Type: provider.RealtimeEventUsage, ResponseID: "a", Usage: &provider.RealtimeUsage{InputTokens: 15, OutputTokens: 1}},
		{Type: provider.RealtimeEventUsage, ResponseID: "b", Usage: &provider.RealtimeUsage{InputTokens: 5, OutputTokens: 4}},
		{Type: provider.RealtimeEventUsage, ResponseID: "a", Usage: &provider.RealtimeUsage{InputTokens: 15, OutputTokens: 3}},
		{Type: provider.RealtimeEventResponseDone, ResponseID: "a"},
		{Type: provider.RealtimeEventResponseDone, ResponseID: "b"},
		{Type: provider.RealtimeEventError, Error: &provider.RealtimeError{Message: "Session expired"}},
	}
	input := make(chan provider.RealtimeEvent, len(events))
	for _, e := range events {
		input <- e
	}
	close(input)
	rt := h.Realtime("voice", "My provider", testRealtime{events: input})
	handler := h.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusSwitchingProtocols)
		session, err := rt.Connect(r.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer session.Close()
		var n int
		for event := range session.Events() {
			if event.Type != events[n].Type {
				t.Fatal("changed event order")
			}
			n++
		}
		if n != len(events) {
			t.Fatalf("received %d events", n)
		}
	}))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/v1/realtime?model=voice", nil))
	r := h.Recent()[0]
	if !r.Stream || r.Provider != "My provider" || r.Model != "voice" || r.InputTokens != 20 || r.OutputTokens != 7 || r.State != StateError || r.Error != "Session expired" {
		t.Fatalf("activity: %+v", r)
	}
}
