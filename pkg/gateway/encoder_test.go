package gateway

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/adrianliechti/wingman-companion/pkg/activity"
	"github.com/adrianliechti/wingman-companion/pkg/local"
	engine "github.com/adrianliechti/wingman-engine"
	"github.com/adrianliechti/wingman/pkg/provider"
)

func (fakeEngine) Embed(_ context.Context, req engine.EmbedRequest) (engine.EmbedResult, error) {
	if len(req.Inputs) == 0 {
		return engine.EmbedResult{}, engine.ErrInvalidRequest
	}
	if req.Inputs[0].Text == "fail" {
		return engine.EmbedResult{}, errors.New("/private/weights")
	}
	if req.Task == "retrieval" {
		if len(req.Inputs) != 4 || req.PromptName != "query" || req.Inputs[0].Image == nil || req.Inputs[0].Image.Bounds().Dx() != 2 ||
			len(req.Inputs[1].Video) != 2 || req.Inputs[1].FPS != 2 || !slices.Equal(req.Inputs[2].Audio, []float32{0, .5}) ||
			len(req.Inputs[3].Parts) != 2 || req.Inputs[3].Parts[0].Text != "first" || req.Inputs[3].Parts[1].Image == nil {
			return engine.EmbedResult{}, engine.ErrInvalidRequest
		}
	}
	result := engine.EmbedResult{InputTokens: 23}
	for range req.Inputs {
		if req.Dimensions == 1 {
			result.Embeddings = append(result.Embeddings, []float32{1})
		} else {
			result.Embeddings = append(result.Embeddings, []float32{1, .25})
		}
	}
	return result, nil
}

func (fakeEngine) Rerank(_ context.Context, req engine.RerankRequest) (engine.RerankResult, error) {
	if req.Query != "which" || req.TopN != 1 || !slices.Equal(req.Documents, []string{"one", "two"}) {
		return engine.RerankResult{}, engine.ErrInvalidRequest
	}
	item := engine.RankingResult{Index: 1, Document: "two", RelevanceScore: .75}
	if req.ReturnEmbeddings {
		item.Embedding = []float32{.25}
	}
	return engine.RerankResult{InputTokens: 29, Results: []engine.RankingResult{item}}, nil
}

func (fakeEngine) Decide(_ context.Context, req engine.DecisionRequest) (engine.DecisionResult, error) {
	if state, _ := json.Marshal(req.State); string(state) != `"fruit"` {
		return engine.DecisionResult{}, engine.ErrInvalidRequest
	}
	confidence := .8
	out := engine.DecisionResult{InputTokens: 18, Answers: map[string]engine.DecisionAnswer{}}
	for key, q := range req.Questions {
		switch q.Type {
		case "noul":
			out.Answers[key] = engine.DecisionAnswer{Type: "noul", Noul: &confidence}
		case "choice":
			out.Answers[key] = engine.DecisionAnswer{Type: "choice", Choice: "1", Probabilities: map[string]float64{"0": .2, "1": .8}, Confidence: &confidence}
		case "score":
			out.Answers[key] = engine.DecisionAnswer{Type: "score", Score: &confidence, Probabilities: map[string]float64{"0": .2, "1": .8}, Confidence: &confidence, Legend: map[string]json.RawMessage{"0": json.RawMessage(`"low"`), "1": json.RawMessage(`"high"`)}}
		default:
			return engine.DecisionResult{}, engine.ErrInvalidRequest
		}
	}
	return out, nil
}

func TestLocalEncoders(t *testing.T) {
	s := testSettings()
	s.Providers = s.Providers[:1]
	s.Normalize()
	found := []local.Found{
		{Name: "Encoder", Inspection: local.Inspection{Supported: true, Path: "/models/tiny", SuggestedModel: "vectors", Embeddings: true, Vision: true}},
		{Name: "Rank", Inspection: local.Inspection{Supported: true, Path: "/models/r", SuggestedModel: "rank", Reranking: true}},
		{Name: "Decide", Inspection: local.Inspection{Supported: true, Path: "/models/d", SuggestedModel: "decide", Decisions: true}},
	}
	g, hub, base := newTestGateway(t, s)
	if err := g.ApplyWithDiscovered(s, found); err != nil {
		t.Fatal(err)
	}
	models := g.Status().Models
	if len(models) != 3 || models[0].Type != "embedder" || models[0].ID != "tiny" || models[1].Type != "reranker" || models[2].Type != "decider" {
		t.Fatalf("model types: %+v", models)
	}
	for _, m := range models {
		if r, _ := do(t, "POST", base+"/v1/chat/completions", `{"model":"`+m.ID+`","messages":[{"role":"user","content":"test"}]}`, nil); r.StatusCode != 404 {
			t.Errorf("%s was exposed as chat", m.ID)
		}
	}
	post := func(path, body string, status int, want ...string) string {
		t.Helper()
		r, data := do(t, "POST", base+"/v1/"+path, body, nil)
		if r.StatusCode != status || strings.Contains(data, "/private/") {
			t.Fatalf("%s: %s %s", path, r.Status, data)
		}
		for _, part := range want {
			if !strings.Contains(data, part) {
				t.Errorf("missing %s in %s", part, data)
			}
		}
		return data
	}
	post("embeddings", `{"model":"tiny","input":["red","blue"]}`, 200, `"embedding":[1,0.25]`, `"index":1`, `"prompt_tokens":23`)
	if r := hub.Recent()[0]; r.Model != "tiny" || r.Provider != "Local" || r.State != activity.StateDone || r.InputTokens != 23 {
		t.Fatal(r)
	}
	post("embeddings", `{"input":"foo","dimensions":1,"encoding_format":"base64"}`, 200, `"embedding":"AACAPw=="`)
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 2, 1))); err != nil {
		t.Fatal(err)
	}
	img := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	post("embeddings", strings.ReplaceAll(`{"input":[{"image":"IMG"},{"video":["IMG","IMG"],"fps":2},{"audio":[0,0.5]},["first",{"image":"IMG"}]],"task":"retrieval","prompt_name":"query"}`, "IMG", img), 200, `"index":3`)
	for _, bad := range []string{`{"input":[]}`, `{"input":{"image":"https://example.org/file.jpg"}}`, `{"input":"hello","dimensions":-1}`, `{"input":{"image":"data:image/png;base64,AAA="}}`, `{"input":{"path":"/tmp/model"}}`, `{"input":[1]}`} {
		post("embeddings", bad, 400)
	}
	post("embeddings", `{"input":"fail"}`, 502)
	post("rerank", `{"model":"rank","query":"which","documents":["one","two"],"texts":["three"]}`, 400)
	post("decisions", `{"model":"decide","state":"fruit","input":"other","questions":{"test":{"type":"noul"}}}`, 400)
	post("embeddings", `{"model":"rank","input":"text"}`, 404)
	post("rerank", `{"model":"rank","query":"which","documents":["one",{"text":"two"}],"top_n":1,"return_embeddings":true}`, 200, `"index":1`, `"relevance_score":0.75`, `"embedding":[0.25]`, `"total_tokens":29`)
	post("rerank", `{"model":"rank","query":"which","texts":["one","two"],"limit":1}`, 200, `"index":1`)
	post("decisions", `{"model":"decide","state":"fruit","questions":{"edible":{"type":"noul"},"rating":{"type":"score","criteria":["low","high"]}}}`, 200, `"noul":0.8`, `"probabilities":[0.2,0.8]`, `"legend":["low","high"]`)
	post("decisions", `{"model":"decide","input":"fruit","questions":[{"type":"binary","instructions":"Is this edible?"},{"type":"choice","instructions":"What type?","choices":[{"value":"meat"},{"value":"fruit"}]},{"type":"score","instructions":"Rate","levels":[{"label":"low","value":0},{"label":"high","value":10}]}]}`, 200, `"fruit"`, `"score":8`)
	if r := hub.Recent()[0]; r.Model != "decide" || r.InputTokens != 18 {
		t.Fatal(r)
	}
}

type remoteVectors struct{}

func (remoteVectors) Embed(_ context.Context, texts []string, opts *provider.EmbedOptions) (*provider.Embedding, error) {
	if len(texts) != 1 || texts[0] != "remote" || opts == nil || *opts.Dimensions != 1 {
		return nil, errors.New("lost input")
	}
	return &provider.Embedding{Model: "remote", Embeddings: [][]float32{{.25}}}, nil
}

func TestRemoteEmbeddingsDelegated(t *testing.T) {
	s := testSettings()
	s.Providers = s.Providers[:1]
	s.Normalize()
	g, _, base := newTestGateway(t, s)
	if err := g.ApplyWithDiscovered(s, []local.Found{{Name: "Encoder", Inspection: local.Inspection{
		Path: "/models/tiny", Supported: true, Embeddings: true,
	}}}); err != nil {
		t.Fatal(err)
	}
	g.cfg.RegisterEmbedder("elsewhere", remoteVectors{})
	r, data := do(t, "POST", base+"/v1/embeddings", `{"model":"elsewhere","input":"remote","dimensions":1}`, nil)
	if r.StatusCode != 200 || !strings.Contains(data, `"embedding":[0.25]`) {
		t.Fatal(data)
	}
}

type encoderAuth struct{}

func (encoderAuth) Authenticate(ctx context.Context, req *http.Request) (context.Context, error) {
	if req.Header.Get("Authorization") != "Bearer expected" {
		return nil, errors.New("denied")
	}
	return ctx, nil
}

func TestLocalEncoderMiddleware(t *testing.T) {
	s := testSettings()
	s.Providers = s.Providers[:1]
	s.Normalize()
	g, _, _ := newTestGateway(t, s)
	if err := g.ApplyWithDiscovered(s, []local.Found{{Name: "encoder", Inspection: local.Inspection{
		Path: "/models/tiny", Supported: true, Embeddings: true,
	}}}); err != nil {
		t.Fatal(err)
	}
	g.cfg.Authorizers = append(g.cfg.Authorizers, encoderAuth{})
	for _, want := range []int{401, 200} {
		var buf bytes.Buffer
		writer := gzip.NewWriter(&buf)
		writer.Write([]byte(`{"model":"tiny","input":{"text":"local"}}`))
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/embeddings", &buf)
		req.Header.Set("Content-Encoding", "gzip")
		req.Header.Set("Content-Type", "application/json")
		if want == 200 {
			req.Header.Set("Authorization", "Bearer expected")
		}
		response := httptest.NewRecorder()
		g.handler.Load().ServeHTTP(response, req)
		if response.Code != want {
			t.Fatalf("wanted %d, got %d %s", want, response.Code, response.Body)
		}
	}
}
