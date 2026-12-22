// Package catalog lists the models an API key can use at OpenAI, Anthropic
// and Google and selects the stable releases to serve.
package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/adrianliechti/wingman-companion/pkg/settings"
)

type Model struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`

	// Type is what Wingman serves the model as: completer, embedder,
	// renderer, synthesizer, transcriber, ... or empty when unknown.
	Type string `json:"type,omitempty"`
}

var client = &http.Client{Timeout: 20 * time.Second}

// Endpoints can be overridden in tests.
var (
	OpenAIURL    = "https://api.openai.com/v1"
	AnthropicURL = "https://api.anthropic.com/v1"
	GeminiURL    = "https://generativelanguage.googleapis.com/v1beta"
)

func List(ctx context.Context, t settings.ProviderType, token string) ([]Model, error) {
	if token == "" {
		return nil, errors.New("API key is required")
	}

	var (
		models []Model
		err    error
	)

	switch t {
	case settings.TypeOpenAI:
		models, err = listOpenAI(ctx, token)
	case settings.TypeAnthropic:
		models, err = listAnthropic(ctx, token)
	case settings.TypeGemini:
		models, err = listGemini(ctx, token)
	default:
		return nil, fmt.Errorf("provider type %q has no model catalog", t)
	}

	if err != nil {
		return nil, err
	}

	return selectModels(t, models), nil
}

// IDs returns the gateway's model list for a provider. Bound the whole
// lookup, including pagination, independently of other accounts.
func IDs(ctx context.Context, p settings.Provider) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	models, err := List(ctx, p.Type, p.Token)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(models))
	for i, m := range models {
		ids[i] = m.ID
	}
	return ids, nil
}

func listOpenAI(ctx context.Context, token string) ([]Model, error) {
	var body struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}

	if err := get(ctx, OpenAIURL+"/models", http.Header{"Authorization": {"Bearer " + token}}, &body); err != nil {
		return nil, err
	}

	var result []Model
	for _, m := range body.Data {
		result = append(result, Model{ID: m.ID})
	}
	return result, nil
}

func listAnthropic(ctx context.Context, token string) ([]Model, error) {
	header := http.Header{
		"X-Api-Key":         {token},
		"Anthropic-Version": {"2023-06-01"},
	}

	var result []Model
	after := ""

	for range 20 {
		u := AnthropicURL + "/models?limit=1000"
		if after != "" {
			u += "&after_id=" + url.QueryEscape(after)
		}

		var body struct {
			Data []struct {
				ID          string `json:"id"`
				DisplayName string `json:"display_name"`
			} `json:"data"`
			HasMore bool   `json:"has_more"`
			LastID  string `json:"last_id"`
		}

		if err := get(ctx, u, header, &body); err != nil {
			return nil, err
		}

		for _, m := range body.Data {
			result = append(result, Model{ID: m.ID, Name: m.DisplayName})
		}

		if !body.HasMore || body.LastID == "" {
			break
		}
		after = body.LastID
	}

	return result, nil
}

func listGemini(ctx context.Context, token string) ([]Model, error) {
	header := http.Header{"X-Goog-Api-Key": {token}}

	var result []Model
	page := ""

	for range 20 {
		u := GeminiURL + "/models?pageSize=1000"
		if page != "" {
			u += "&pageToken=" + url.QueryEscape(page)
		}

		var body struct {
			Models []struct {
				Name        string `json:"name"`
				DisplayName string `json:"displayName"`
			} `json:"models"`
			NextPageToken string `json:"nextPageToken"`
		}

		if err := get(ctx, u, header, &body); err != nil {
			return nil, err
		}

		for _, m := range body.Models {
			id := strings.TrimPrefix(m.Name, "models/")
			result = append(result, Model{ID: id, Name: m.DisplayName})
		}

		if body.NextPageToken == "" {
			break
		}
		page = body.NextPageToken
	}

	return result, nil
}

func get(ctx context.Context, u string, header http.Header, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header = header
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", resp.Status, errorMessage(data))
	}

	return json.Unmarshal(data, out)
}

func errorMessage(data []byte) string {
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &body) == nil && body.Error.Message != "" {
		return body.Error.Message
	}
	s := strings.TrimSpace(string(data))
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}
