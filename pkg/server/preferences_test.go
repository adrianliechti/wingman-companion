package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/adrianliechti/wingman-companion/pkg/settings"
)

const chatChoice = `{"chat_model":{"id":"qwen4-35b-a3b","type":"completer","kind":"local","provider":"Local"}}`

func TestPreferencesAcrossWindowsAndRestarts(t *testing.T) {
	s, store := newTestServer(t)
	if code, body := call(t, s, "GET", "/api/preferences", ""); code != 200 || strings.TrimSpace(body) != "{}" {
		t.Fatalf("initial preferences: %d %s", code, body)
	}
	patches := []string{
		chatChoice,
		`{"tool_model":{"id":"qwen-image","type":"renderer","kind":"local","provider":"Local"}}`,
		`{"transcriber":{"id":"whisper","type":"transcriber","kind":"local","provider":"Local"}}`,
		`{"synthesizer":{"id":"tts","type":"synthesizer","kind":"remote","provider":"Test Cloud"}}`,
		`{"voice":"cedar"}`,
		`{"local_voice":"de_female"}`,
		`{"aspect":"16:9","resolution":"1K"}`,
	}
	var wg sync.WaitGroup
	for _, patch := range patches {
		wg.Go(func() {
			if code, body := call(t, s, "PATCH", "/api/preferences", patch); code != 200 {
				t.Errorf("saving %s: %d %s", patch, code, body)
			}
		})
	}
	wg.Wait()

	// Saving UI preferences must not rewrite gateway settings or refresh models.
	if _, err := os.Stat(store.Path()); !os.IsNotExist(err) {
		t.Fatalf("unexpected gateway settings file: %v", err)
	}
	if runtime.GOOS != "windows" {
		file, err := os.Stat(filepath.Join(filepath.Dir(store.Path()), "preferences.json"))
		if err != nil || file.Mode().Perm()&0077 != 0 {
			t.Fatalf("preferences file is not private: %v %v", file, err)
		}
	}
	reopened, err := settings.Open(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	s = New(Options{Settings: reopened})
	code, body := call(t, s, "GET", "/api/preferences", "")
	var saved settings.Preferences
	if code != 200 || json.Unmarshal([]byte(body), &saved) != nil ||
		saved.ChatModel == nil || saved.ChatModel.ID != "qwen4-35b-a3b" ||
		saved.ToolModel == nil || saved.ToolModel.ID != "qwen-image" ||
		saved.Transcriber == nil || saved.Transcriber.ID != "whisper" ||
		saved.Synthesizer == nil || saved.Synthesizer.ID != "tts" ||
		saved.Voice == nil || *saved.Voice != "cedar" || saved.LocalVoice == nil || *saved.LocalVoice != "de_female" ||
		saved.Aspect == nil || *saved.Aspect != "16:9" ||
		saved.Resolution == nil || *saved.Resolution != "1K" {
		t.Fatalf("lost settings across restart: %d %s", code, body)
	}
	code, body = call(t, s, "PATCH", "/api/preferences", `{"tool_model":null,"voice":null}`)
	if code != 200 || strings.Contains(body, "tool_model") || strings.Contains(body, `"voice"`) || !strings.Contains(body, "de_female") || !strings.Contains(body, "qwen4-35b-a3b") {
		t.Fatalf("partial reset: %d %s", code, body)
	}
}

func TestInvalidPreferencesLeavePreviousSelectionIntact(t *testing.T) {
	s, store := newTestServer(t)
	code, saved := call(t, s, "PATCH", "/api/preferences", chatChoice)
	if code != 200 {
		t.Fatal(saved)
	}
	for _, patch := range []string{
		"", "null", "[]", `{} {}`, `{"voice":42}`, `{"chat_model":{"id":"missing-provider"}}`,
		`{"voice":"alloy","text":"private"}`, `{"token":"secret"}`, `{"image":"data:image/png;base64,AA=="}`,
		strings.Replace(chatChoice, "completer", "renderer", 1),
		strings.Replace(chatChoice, "local", "other", 1),
		strings.Replace(chatChoice, "qwen4-35b-a3b", "invalid name", 1),
		`{"voice":"` + strings.Repeat("x", 8192) + `"}`,
	} {
		if code, body := call(t, s, "PATCH", "/api/preferences", patch); code != http.StatusBadRequest {
			t.Errorf("accepted invalid preferences: %d %s", code, body)
		}
	}
	if _, body := call(t, s, "GET", "/api/preferences", ""); body != saved {
		t.Fatalf("rejected patch changed saved preferences: %s", body)
	}

	// Never replace a damaged file with defaults when another setting changes.
	file := filepath.Join(filepath.Dir(store.Path()), "preferences.json")
	if err := os.WriteFile(file, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"GET", "PATCH"} {
		if code, _ := call(t, s, method, "/api/preferences", chatChoice); code != 500 {
			t.Fatalf("%s returned %d for broken preferences", method, code)
		}
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "{" {
		t.Fatalf("damaged file overwritten: %v %s", err, data)
	}
}
