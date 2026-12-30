package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
)

// Shortcut is local to the native app. Saving providers or refreshing a
// catalog must never overwrite a shortcut edited in another window.
type Shortcut struct {
	Enabled  bool   `json:"enabled"`
	Shortcut string `json:"shortcut"`
}

func (s *Store) shortcutPath() string {
	return filepath.Join(filepath.Dir(s.path), "quick-entry.json")
}

func (s *Store) QuickEntry() (Shortcut, error) {
	defaults := Shortcut{Shortcut: "Ctrl+Alt+Space"}
	if runtime.GOOS == "darwin" {
		defaults.Shortcut = "Alt+Space"
	}
	data, err := os.ReadFile(s.shortcutPath())
	if errors.Is(err, os.ErrNotExist) {
		return defaults, nil
	}
	if err != nil {
		return defaults, err
	}
	prefs := defaults
	if err := json.Unmarshal(data, &prefs); err != nil {
		return defaults, err
	}
	return prefs, nil
}

func (s *Store) SaveQuickEntry(prefs Shortcut) error {
	return writeJSON(s.shortcutPath(), prefs)
}

// ModelChoice identifies a destination, even if another provider later
// registers the same model ID. Capabilities always come from the live gateway.
type ModelChoice struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Kind     string `json:"kind"`
	Provider string `json:"provider"`
}

func (m *ModelChoice) valid(types ...string) bool {
	return m == nil || validModelID(m.ID) && m.Provider != "" && (m.Kind == "local" || m.Kind == "remote") && slices.Contains(types, m.Type)
}

// Preferences are shared by the UI windows. Keeping them separate from
// provider settings avoids a gateway reload every time the user makes a choice.
type Preferences struct {
	ChatModel   *ModelChoice `json:"chat_model,omitempty"`
	ToolModel   *ModelChoice `json:"tool_model,omitempty"`
	Transcriber *ModelChoice `json:"transcriber,omitempty"`
	Synthesizer *ModelChoice `json:"synthesizer,omitempty"`
	Voice       *string      `json:"voice,omitempty"`
	LocalVoice  *string      `json:"local_voice,omitempty"`
	Aspect      *string      `json:"aspect,omitempty"`
	Resolution  *string      `json:"resolution,omitempty"`
}

func (s *Store) preferencesPath() string {
	return filepath.Join(filepath.Dir(s.path), "preferences.json")
}

func (s *Store) Preferences() (Preferences, error) {
	var prefs Preferences
	data, err := os.ReadFile(s.preferencesPath())
	if errors.Is(err, os.ErrNotExist) {
		return prefs, nil
	}
	if err != nil {
		return prefs, err
	}
	err = json.Unmarshal(data, &prefs)
	return prefs, err
}

var ErrInvalidPreferences = errors.New("Invalid UI preferences.")

// PatchPreferences applies only supplied fields to the latest file. Serialize
// the read and write together so two windows cannot overwrite unrelated edits.
func (s *Store) PatchPreferences(patch []byte) (Preferences, error) {
	// Validate each supplied choice independently. A partial model must
	// never inherit an unrelated provider from an older selection.
	patch = bytes.TrimSpace(patch)
	var changes Preferences
	decoder := json.NewDecoder(bytes.NewReader(patch))
	decoder.DisallowUnknownFields()
	if len(patch) == 0 || patch[0] != '{' || decoder.Decode(&changes) != nil ||
		!changes.ChatModel.valid("completer") || !changes.ToolModel.valid("renderer", "transcriber", "synthesizer") ||
		!changes.Transcriber.valid("transcriber") || !changes.Synthesizer.valid("synthesizer") {
		return Preferences{}, ErrInvalidPreferences
	}
	for _, value := range []*string{changes.Voice, changes.LocalVoice, changes.Aspect, changes.Resolution} {
		if value != nil && !validModelID(*value) {
			return Preferences{}, ErrInvalidPreferences
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	prefs, err := s.Preferences()
	if err != nil {
		return Preferences{}, err
	}
	before, _ := json.Marshal(prefs)
	if err := json.Unmarshal(patch, &prefs); err != nil {
		return Preferences{}, ErrInvalidPreferences
	}
	if after, _ := json.Marshal(prefs); bytes.Equal(before, after) {
		return prefs, nil
	}
	if err := writeJSON(s.preferencesPath(), prefs); err != nil {
		return Preferences{}, err
	}
	return prefs, nil
}
