package gateway

import (
	"bytes"
	"context"
	"errors"
	"iter"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/adrianliechti/wingman-companion/pkg/activity"
	"github.com/adrianliechti/wingman-companion/pkg/local"
	engine "github.com/adrianliechti/wingman-engine"
	"github.com/adrianliechti/wingman/pkg/provider"
)

func (fakeEngine) Synthesize(_ context.Context, req engine.SpeechRequest) (engine.SpeechResult, error) {
	if req.Input == "fail" {
		return engine.SpeechResult{}, errors.New("internal path /private/model")
	}
	return engine.SpeechResult{Samples: make([]float32, 24000), SampleRate: 24000}, nil
}

func (fakeEngine) Transcribe(_ context.Context, req engine.TranscribeRequest) (engine.Transcription, error) {
	if len(req.Audio) != 16000 {
		return engine.Transcription{}, engine.ErrInvalidRequest
	}
	result := engine.Transcription{Text: "Hello", Language: "en", Duration: 1}
	if req.Timestamps {
		result.Segments = []engine.TranscriptSegment{{Start: .1, End: .8, Text: "Hello"}}
	}
	return result, nil
}

func TestLocalAudioEndpoints(t *testing.T) {
	s := testSettings()
	s.Providers = s.Providers[:1]
	s.Normalize()
	g, hub, base := newTestGateway(t, s)
	// A saved model ID can differ from the directory and give no hint of
	// the task. Only the inspection should determine the API.
	found := []local.Found{
		{Name: "Speaker", Inspection: local.Inspection{Supported: true, Path: "/models/tiny", SuggestedModel: "speaker", SpeechGeneration: true, Voices: []string{"casual_male", "de_female"}}},
		{Name: "Listener", Inspection: local.Inspection{Supported: true, Path: "/models/Listener", SuggestedModel: "listener", Transcription: true}},
	}
	if err := g.ApplyWithDiscovered(s, found); err != nil {
		t.Fatal(err)
	}
	models := g.Status().Models
	if len(models) != 2 || models[0].ID != "tiny" || models[0].Type != "synthesizer" || models[1].Type != "transcriber" {
		t.Fatalf("models: %+v", models)
	}
	if _, body := do(t, "GET", base+"/v1/models", "", nil); !strings.Contains(body, `"id":"tiny"`) || !strings.Contains(body, `"id":"listener"`) {
		t.Fatalf("model list: %s", body)
	}
	for _, id := range []string{"tiny", "listener"} {
		if resp, _ := do(t, "POST", base+"/v1/chat/completions", `{"model":"`+id+`","messages":[{"role":"user","content":"Hi"}]}`, nil); resp.StatusCode != 404 {
			t.Errorf("audio model %s appeared in chat", id)
		}
	}

	speech := base + "/v1/audio/speech"
	for _, body := range []string{`{"input":""}`, `{"input":"Hi","speed":2}`, `{"input":"Hi","response_format":"bogus"}`} {
		if resp, b := do(t, "POST", speech, body, nil); resp.StatusCode != 400 {
			t.Fatalf("invalid speech: %s %s", resp.Status, b)
		}
	}
	if resp, b := do(t, "POST", speech, `{"input":"fail"}`, nil); resp.StatusCode != 502 || strings.Contains(b, "/private") {
		t.Fatalf("speech error: %s %s", resp.Status, b)
	}
	resp, wav := do(t, "POST", speech, `{"model":"tiny","voice":"default","input":"Hi","response_format":"wav"}`, nil)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "audio/wav" || !strings.HasPrefix(wav, "RIFF") {
		t.Fatalf("speech: %s %d bytes", resp.Status, len(wav))
	}
	if r := hub.Recent()[0]; r.State != activity.StateDone || r.Model != "tiny" || r.Provider != "Local" {
		t.Fatalf("speech activity: %+v", r)
	}

	transcribe := func(input, format string, status int) string {
		t.Helper()
		var buf bytes.Buffer
		form := multipart.NewWriter(&buf)
		file, err := form.CreateFormFile("file", "recording.wav")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(input)); err != nil {
			t.Fatal(err)
		}
		if err := form.WriteField("model", "listener"); err != nil {
			t.Fatal(err)
		}
		if err := form.WriteField("response_format", format); err != nil {
			t.Fatal(err)
		}
		if err := form.Close(); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/audio/transcriptions", &buf)
		r.Header.Set("Content-Type", form.FormDataContentType())
		w := httptest.NewRecorder()
		g.ServeApp(w, r)
		if w.Code != status {
			t.Fatalf("transcription: %d %s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if got := transcribe(wav, "verbose_json", 200); !strings.Contains(got, `"text":"Hello"`) || !strings.Contains(got, `"start":0.1,"end":0.8`) {
		t.Fatalf("transcript: %s", got)
	}
	if r := hub.Recent()[0]; r.State != activity.StateDone || r.Model != "listener" || r.Provider != "Local" {
		t.Fatalf("transcription activity: %+v", r)
	}
	transcribe(wav, "diarized_json", 400)
	transcribe("RIFF", "json", 400)
	if r := hub.Recent()[0]; r.State != activity.StateError || r.Error == "" || r.Model != "listener" || r.Provider != "Local" {
		t.Fatalf("failed transcription activity: %+v", r)
	}

	// A partial copy loses its capabilities even if a saved override remains.
	found[0].Inspection = local.Inspection{Path: "/models/tiny", Architecture: "voxtral_tts", Reason: "missing weights"}
	if err := g.ApplyWithDiscovered(s, found); err != nil {
		t.Fatal(err)
	}
	if models := g.Status().Models; len(models) != 1 || models[0].ID != "listener" {
		t.Fatalf("incomplete checkpoint still served: %+v", models)
	}
}

func TestCloudSpeechModelTypes(t *testing.T) {
	s := testSettings()
	s.Providers[1].Models = []string{"gpt-4o-mini-tts", "gpt-transcribe", "gpt-realtime-whisper"}
	s.Providers[3].Disabled = false
	s.Providers[3].Models = []string{"gemini-3.5-flash-tts", "gemini-3.5-transcribe", "gemini-3.5-transcribe-live"}
	g, _, _ := newTestGateway(t, s)
	var types []string
	for _, m := range g.Status().Models {
		if m.Kind == "remote" {
			types = append(types, m.Type)
		}
	}
	if got := strings.Join(types, " "); got != "synthesizer transcriber realtime completer synthesizer transcriber realtime" {
		t.Fatalf("cloud capabilities: %s", got)
	}
}

type interruptedSpeech struct{}

func (interruptedSpeech) Synthesize(context.Context, string, *provider.SynthesizeOptions) iter.Seq2[*provider.Synthesis, error] {
	return func(yield func(*provider.Synthesis, error) bool) {
		if yield(&provider.Synthesis{Content: []byte("audio")}, nil) {
			yield(nil, errors.New("speech stream interrupted"))
		}
	}
}

func TestSpeechStreamActivity(t *testing.T) {
	g, hub, base := newTestGateway(t, testSettings())
	g.cfg.RegisterSynthesizer("voice", hub.Synthesizer("voice", "Studio", interruptedSpeech{}))
	resp, body := do(t, "POST", base+"/v1/audio/speech", `{"model":"voice","input":"hello","stream_format":"sse"}`, nil)
	if resp.StatusCode != 200 || !strings.Contains(body, "speech.audio.delta") || !strings.Contains(body, "speech stream interrupted") {
		t.Fatalf("stream: %s %s", resp.Status, body)
	}
	r := hub.Recent()[0]
	if r.Status != 200 || r.State != activity.StateError || !r.Stream || r.Error != "speech stream interrupted" ||
		r.Model != "voice" || r.Provider != "Studio" || hub.Totals().Errors != 1 {
		t.Fatalf("stream activity: %+v", r)
	}
}
