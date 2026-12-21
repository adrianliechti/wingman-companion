package catalog

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/adrianliechti/wingman-desktop/pkg/settings"
)

func latestIDs(t settings.ProviderType, ids ...string) []string {
	models := make([]Model, len(ids))
	for i, id := range ids {
		models[i] = Model{ID: id}
	}
	return markLatest(t, models)
}

func TestLatestOpenAI(t *testing.T) {
	got := latestIDs(settings.TypeOpenAI,
		"gpt-6-astra", "gpt-6.2-astra", "gpt-6.3-astra", "gpt-6.3-astra-2026-12-01",
		"gpt-6-sol", "gpt-6.1-sol", "gpt-6.2-sol", "gpt-6-luna", "gpt-6.1-terra",
		"gpt-5.6-luna", "gpt-5.5-pro", "gpt-6-cyber", "gpt-4o", "chat-latest", "text-embedding-3-large")

	want := []string{"gpt-6.3-astra", "gpt-6.2-sol", "gpt-6.1-terra", "gpt-6-luna"}
	if !slices.Equal(got, want) {
		t.Fatalf("latest = %v", got)
	}

	// A new release replaces its predecessor; 6.10 is newer than 6.9.
	got = latestIDs(settings.TypeOpenAI, "gpt-6.9-astra", "gpt-6.10-astra", "gpt-7-sol", "gpt-6.2-sol")
	if !slices.Equal(got, []string{"gpt-6.10-astra", "gpt-7-sol"}) {
		t.Fatalf("newer = %v", got)
	}
}

func TestLatestOpenAIVoice(t *testing.T) {
	got := latestIDs(settings.TypeOpenAI,
		"gpt-realtime", "gpt-realtime-2025-08-28", "gpt-realtime-2", "gpt-realtime-2.1", "gpt-realtime-2.1-mini",
		"gpt-realtime-mini-2025-12-15", "gpt-realtime-translate", "gpt-realtime-whisper", "gpt-live-1.2",
		"gpt-live-transcribe", "gpt-transcribe", "gpt-4o-transcribe", "gpt-4o-mini-transcribe-2025-12-15",
		"gpt-4o-mini-tts", "whisper-1", "gpt-6-luna")

	want := []string{"gpt-6-luna", "gpt-realtime-2.1", "gpt-realtime-whisper", "gpt-live-transcribe", "gpt-transcribe"}
	if !slices.Equal(got, want) {
		t.Fatalf("latest = %v", got)
	}

	// Versioned releases replace the unversioned first one.
	got = latestIDs(settings.TypeOpenAI, "gpt-realtime-2.1", "gpt-realtime-3", "gpt-transcribe", "gpt-transcribe-2")
	if !slices.Equal(got, []string{"gpt-realtime-3", "gpt-transcribe-2"}) {
		t.Fatalf("newer = %v", got)
	}
}

func TestLatestAnthropic(t *testing.T) {
	got := latestIDs(settings.TypeAnthropic,
		"claude-fable-5-2", "claude-fable-5-1", "claude-fable-5", "claude-mythos-5-2",
		"claude-opus-5-6", "claude-opus-5-5", "claude-opus-5", "claude-opus-4-8", "claude-opus-4-5-20251101",
		"claude-sonnet-5-6", "claude-sonnet-5-5", "claude-sonnet-4-6", "claude-haiku-5-5", "claude-haiku-4-5-20251001")

	want := []string{"claude-fable-5-2", "claude-opus-5-6", "claude-sonnet-5-6", "claude-haiku-5-5"}
	if !slices.Equal(got, want) {
		t.Fatalf("latest = %v", got)
	}

	// A whole-number release is newer than the previous point release.
	if got := latestIDs(settings.TypeAnthropic, "claude-opus-5-5", "claude-opus-6"); !slices.Equal(got, []string{"claude-opus-6"}) {
		t.Fatalf("opus 6 = %v", got)
	}
}

func TestLatestGemini(t *testing.T) {
	got := latestIDs(settings.TypeGemini,
		"gemini-4-carbon", "gemini-4-argon", "gemini-4-neon", "gemini-helium", "gemini-4-hydrogen",
		"gemini-4-live", "gemini-3.8-live", "gemini-3.8-live-extended-thinking", "gemini-4-live-translate",
		"gemini-live-1", "gemini-live-duplex-1", "gemini-2.5-flash-native-audio-preview-12-2025",
		"gemini-3.8-flash", "gemini-3.5-flash-lite", "gemini-3.1-pro-preview",
		"gemini-embedding-2", "gemini-flash-latest")

	want := []string{"gemini-4-carbon", "gemini-4-neon", "gemini-helium", "gemini-4-live"}
	if !slices.Equal(got, want) {
		t.Fatalf("latest = %v", got)
	}

	if got := latestIDs(settings.TypeGemini, "gemini-helium", "gemini-4.1-helium"); !slices.Equal(got, []string{"gemini-4.1-helium"}) {
		t.Fatalf("helium = %v", got)
	}
}

func TestListPutsLatestFirst(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-test" {
			http.Error(w, `{"error":{"message":"bad key"}}`, http.StatusUnauthorized)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{
			{"id": "gpt-4o"}, {"id": "gpt-6-luna"}, {"id": "gpt-6.3-astra"}, {"id": "gpt-6.2-astra"}, {"id": "text-embedding-3-large"},
		}})
	}))
	defer srv.Close()

	defer func(u string) { OpenAIURL = u }(OpenAIURL)
	OpenAIURL = srv.URL

	models, err := List(context.Background(), settings.TypeOpenAI, "sk-test")
	if err != nil {
		t.Fatal(err)
	}

	var ids []string
	for _, m := range models {
		ids = append(ids, m.ID)
		if m.Latest != (m.ID == "gpt-6.3-astra" || m.ID == "gpt-6-luna") {
			t.Errorf("%s latest = %v", m.ID, m.Latest)
		}
	}
	want := []string{"gpt-6.3-astra", "gpt-6-luna", "gpt-4o", "gpt-6.2-astra", "text-embedding-3-large"}
	if !slices.Equal(ids, want) {
		t.Fatalf("order = %v", ids)
	}
}
