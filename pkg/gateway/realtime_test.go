package gateway

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/adrianliechti/wingman-companion/pkg/activity"
	"github.com/gorilla/websocket"
)

// Wingman opens the upstream connection lazily on the first turn. Exercise
// the real listener, origin checks, upgrade, routing and wire protocol without a key.
func TestRealtimeWebSocket(t *testing.T) {
	s := testSettings()
	s.Providers[1].Models = []string{"gpt-realtime-whisper", "gpt-transcribe", "gpt-realtime-2.1", "gpt-live-transcribe", "gpt-realtime-translate"}
	s.Providers[3].Disabled = false
	s.Providers[3].Models = []string{"gemini-4-live", "gemini-4-live-translate", "gemini-3.5-transcribe-live"}
	_, hub, base := newTestGateway(t, s)
	ws := "ws" + strings.TrimPrefix(base, "http") + "/v1/realtime"
	foreign := http.Header{"Origin": {"https://app.example"}, "Authorization": {"Bearer old-token"}}

	for _, tc := range []struct {
		query  string
		header http.Header
		status int
	}{
		{"?model=gpt-realtime-2.1", foreign, http.StatusForbidden},
		{"?model=tiny", nil, http.StatusNotFound},
	} {
		conn, resp, err := websocket.DefaultDialer.DialContext(t.Context(), ws+tc.query, tc.header)
		if conn != nil {
			conn.Close()
		}
		if err == nil || resp == nil || resp.StatusCode != tc.status {
			t.Fatalf("upgrade %s: %v %v", tc.query, resp, err)
		}
		resp.Body.Close()
	}
	for _, tc := range []struct{ path, model, kind string }{
		{"", "gpt-realtime-2.1", "realtime"},
		{"?model=gpt-realtime-2.1", "gpt-realtime-2.1", "realtime"},
		{"?model=gemini-4-live", "gemini-4-live", "realtime"},
		{"?intent=transcription", "gpt-realtime-whisper", "transcription"},
		{"?intent=transcription", "gpt-live-transcribe", "transcription"},
		{"?intent=transcription", "gpt-transcribe", "transcription"},
		{"?intent=transcription", "gemini-3.5-transcribe-live", "transcription"},
		{"/translations?model=gpt-realtime-translate", "gpt-realtime-translate", "translation"},
		{"/translations?model=gemini-4-live-translate", "gemini-4-live-translate", "translation"},
	} {
		t.Run(tc.model, func(t *testing.T) {
			records, stop := hub.Subscribe()
			defer stop()
			conn, _, err := websocket.DefaultDialer.DialContext(t.Context(), ws+tc.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			read := func(want string) string {
				t.Helper()
				var event struct {
					Type    string
					Session struct {
						Model string
						Audio struct {
							Input struct{ Transcription struct{ Model string } }
						}
					}
					Error struct{ Message string }
				}
				if err := conn.ReadJSON(&event); err != nil {
					t.Fatal(err)
				}
				if event.Type != want {
					t.Fatalf("expected %s, got %s %s", want, event.Type, event.Error.Message)
				}
				if tc.kind == "transcription" {
					return event.Session.Audio.Input.Transcription.Model
				}
				return event.Session.Model
			}

			read("session.created")
			session := map[string]any{"type": tc.kind}
			switch tc.kind {
			case "transcription":
				session["audio"] = map[string]any{"input": map[string]any{"transcription": map[string]any{"model": tc.model}}}
			case "translation":
				session = map[string]any{"audio": map[string]any{"output": map[string]any{"language": "en"}}}
			default:
				read("conversation.created")
				session["instructions"] = "Keep it short."
			}
			if err := conn.WriteJSON(map[string]any{"type": "session.update", "session": session}); err != nil {
				t.Fatal(err)
			}
			if got := read("session.updated"); got != tc.model {
				t.Fatalf("session model = %q", got)
			}
			if err := conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "")); err != nil {
				t.Fatal(err)
			}
			timeout := time.After(5 * time.Second)
			for {
				select {
				case r := <-records:
					if r.State == activity.StateRunning {
						continue
					}
					if r.State != activity.StateDone || r.Status != http.StatusSwitchingProtocols || !r.Stream || (tc.kind != "transcription" && r.Model != tc.model) {
						t.Fatalf("activity: %+v", r)
					}
					return
				case <-timeout:
					t.Fatal("websocket request did not finish")
				}
			}
		})
	}
}
