package gateway

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"iter"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/adrianliechti/wingman-companion/pkg/activity"
	"github.com/adrianliechti/wingman-companion/pkg/local"
	"github.com/adrianliechti/wingman-companion/pkg/settings"
	engine "github.com/adrianliechti/wingman-engine"
)

type fakeEngine struct{ *engine.Engine }

func (fakeEngine) Generate(ctx context.Context, r engine.Request) iter.Seq2[engine.Chunk, error] {
	return func(yield func(engine.Chunk, error) bool) {
		text := "Hello from local"
		if len(r.Messages) == 1 {
			parts := r.Messages[0].Parts
			if len(parts) == 2 && parts[0].Image != nil {
				size := parts[0].Image.Bounds().Size()
				text = fmt.Sprintf("Image %dx%d: %s", size.X, size.Y, parts[1].Text)
			}
		}
		if !yield(engine.Chunk{Text: text}, nil) {
			return
		}
		yield(engine.Chunk{Finish: engine.EndTurn, InputTokens: 12, OutputTokens: 4, CachedTokens: 2}, nil)
	}
}

func (fakeEngine) StreamsThinking() bool { return false }
func (fakeEngine) Close()                {}

func TestLocalWeightLayouts(t *testing.T) {
	opened := make(chan engine.Options, 1)
	m := local.NewManager(func(_ string, opts engine.Options) (local.Engine, error) {
		opened <- opts
		return fakeEngine{}, nil
	})
	g := New(activity.New(10), m)
	defer m.Close(t.Context())
	defer g.Close(t.Context())

	s := testSettings()
	s.Providers = s.Providers[:1]
	s.Normalize()
	l := s.Providers[0].Local
	l.Backend, l.Bits, l.ExpertBits, l.ExpertGroupSize = "metal", 8, 4, 64
	l.ExpertCacheMiB, l.KVBits = 4096, 8
	found := []local.Found{{Name: "tiny", Inspection: local.Inspection{
		Path: l.Path, SuggestedModel: l.Model, Supported: true, Routed: true,
	}}}
	check := func(bits, experts, group int, cache int64) {
		t.Helper()
		if err := g.ApplyWithDiscovered(s, found); err != nil {
			t.Fatal(err)
		}
		body := `{"model":"tiny","messages":[{"role":"user","content":"hello"}]}`
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		g.ServeApp(w, req)
		if w.Code != 200 {
			t.Fatal(w.Body.String())
		}
		select {
		case opts := <-opened:
			if opts.Bits != bits || opts.ExpertBits != experts || opts.ExpertGroupSize != group || opts.ExpertCacheBytes != cache || opts.KVBits != 8 {
				t.Fatalf("unexpected engine options: %+v", opts)
			}
		default:
			t.Fatal("reused a model after its weights changed")
		}
	}
	check(8, 4, 64, 4<<30)
	// Replacing the folder must discard stale packing options and reload
	// the weights even when only the package ID changes.
	found[0].Package = &engine.PackageInfo{ID: "first", Bits: 8}
	check(0, 0, 0, 4<<30)
	found[0].Package = &engine.PackageInfo{ID: "second", Bits: 8}
	check(0, 0, 0, 4<<30)
	found[0].Package, found[0].ModelOptNVFP4, found[0].Routed = nil, true, false
	check(0, 0, 0, 0)
	if l.Bits != 8 || l.ExpertBits != 4 || l.ExpertGroupSize != 64 || l.ExpertCacheMiB != 4096 {
		t.Fatal("gateway mutated the saved settings")
	}
	// The engine options alone cannot distinguish a source-precision
	// snapshot from an NVFP4 replacement at the same path.
	l.Bits, l.ExpertBits, l.ExpertGroupSize, l.ExpertCacheMiB = 0, 0, 0, 0
	found[0].ModelOptNVFP4 = false
	check(0, 0, 0, 0)
}

func TestImageCapabilitiesAndRouting(t *testing.T) {
	s := testSettings()
	s.Providers = s.Providers[:1]
	s.Normalize()
	g, hub, _ := newTestGateway(t, s)
	// The customized model keeps its served name and gets vision from the
	// checkpoint. The generator is served directly from the models folder.
	found := []local.Found{
		{Name: "Camera", Inspection: local.Inspection{
			Path: "/models/tiny", SuggestedModel: "camera", Supported: true, Vision: true,
		}},
		{Name: "Paint", Inspection: local.Inspection{
			Path: "/models/Paint", SuggestedModel: "paint", Supported: true, ImageGeneration: true,
		}},
	}
	if err := g.ApplyWithDiscovered(s, found); err != nil {
		t.Fatal(err)
	}
	models := g.Status().Models
	if len(models) != 2 || models[0].ID != "tiny" || !models[0].Vision || models[0].Type != "completer" ||
		models[1].ID != "paint" || models[1].Vision || models[1].Type != "renderer" {
		t.Fatalf("models: %+v", models)
	}
	post := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		g.ServeApp(w, req)
		return w
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	data := base64.StdEncoding.EncodeToString(buf.Bytes())
	w := post("chat/completions", `{"model":"tiny","stream":true,"messages":[{"role":"user","content":[
		{"type":"image_url","image_url":{"url":"data:image/png;base64,`+data+`"}},
		{"type":"text","text":"What color?"}]}]}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Image 3x2: What color?") {
		t.Fatalf("vision: %d %s", w.Code, w.Body.String())
	}

	w = post("chat/completions", `{"model":"paint","messages":[{"role":"user","content":"test"}]}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("renderer used for chat: %d %s", w.Code, w.Body.String())
	}
	// Exercise the real engine renderer up to its input validation, without
	// needing diffusion weights or a GPU in the test suite.
	w = post("images/generations", `{"model":"paint","prompt":"kite","resolution":"8K"}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "supported resolutions") {
		t.Fatalf("generation: %d %s", w.Code, w.Body.String())
	}
	if r := hub.Recent()[0]; r.Model != "paint" || r.Provider != "Local" || r.State != activity.StateError || r.Error == "" {
		t.Fatalf("generation activity: %+v", r)
	}
}

func newTestGateway(t *testing.T, s settings.Settings) (*Gateway, *activity.Hub, string) {
	t.Helper()

	hub := activity.New(100)
	locals := local.NewManager(func(string, engine.Options) (local.Engine, error) { return fakeEngine{}, nil })
	g := New(hub, locals)

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		g.Close(ctx)
		locals.Close(ctx)
	})

	s.Normalize()
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := g.Apply(s); err != nil {
		t.Fatal(err)
	}

	st := g.Status()
	if !st.Listening {
		t.Fatalf("not listening: %s", st.Error)
	}

	return g, hub, strings.TrimSuffix(st.URL, "/v1")
}

func testSettings() settings.Settings {
	return settings.Settings{
		Server: settings.Server{Address: "127.0.0.1:0"},
		Providers: []settings.Provider{
			{Type: settings.TypeLocal, Local: &settings.Local{Model: "tiny", Path: "/models/tiny", Bits: 4, IdleTimeout: 300}},
			{Type: settings.TypeOpenAI, Token: "sk-test-123", Models: []string{"gpt-6-luna", "text-embedding-3-small", "custom-thing"}},
			{Type: settings.TypeAnthropic, Token: "sk-ant-test", Models: []string{"claude-opus-5-5"}},
			{Type: settings.TypeGemini, Token: "AIza-test", Models: []string{"gemini-4-neon"}, Disabled: true},
		},
	}
}

func do(t *testing.T, method, url, body string, header map[string]string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range header {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp, string(data)
}

func TestModelsListsRemoteAndLocal(t *testing.T) {
	_, _, base := newTestGateway(t, testSettings())

	resp, body := do(t, "GET", base+"/v1/models", "", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}

	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatal(err)
	}

	var ids []string
	for _, m := range list.Data {
		ids = append(ids, m.ID)
	}

	for _, want := range []string{"tiny", "gpt-6-luna", "text-embedding-3-small", "custom-thing", "claude-opus-5-5"} {
		if !slices.Contains(ids, want) {
			t.Errorf("missing %s in %v", want, ids)
		}
	}
	if slices.Contains(ids, "gemini-4-neon") {
		t.Errorf("disabled provider listed: %v", ids)
	}
}

func TestLocalChatCompletionIsRecorded(t *testing.T) {
	_, hub, base := newTestGateway(t, testSettings())

	resp, body := do(t, "POST", base+"/v1/chat/completions",
		`{"model":"tiny","messages":[{"role":"user","content":"Hi"}]}`,
		map[string]string{"User-Agent": "OpenAI/Python 2.1.0"})
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	if !strings.Contains(body, "Hello from local") {
		t.Fatalf("body: %s", body)
	}

	records := hub.Recent()
	if len(records) != 1 {
		t.Fatalf("records: %+v", records)
	}

	r := records[0]
	if r.Model != "tiny" || r.Provider != "Local" || r.State != activity.StateDone || r.Status != 200 {
		t.Fatalf("record: %+v", r)
	}
	if r.InputTokens != 12 || r.OutputTokens != 4 || r.CachedTokens != 2 {
		t.Fatalf("tokens: %+v", r)
	}
	if r.Client != "OpenAI/Python" || r.API != "openai" {
		t.Fatalf("client/api: %+v", r)
	}
}

func TestStreamingChatCompletion(t *testing.T) {
	_, hub, base := newTestGateway(t, testSettings())

	resp, body := do(t, "POST", base+"/v1/chat/completions",
		`{"model":"tiny","stream":true,"messages":[{"role":"user","content":"Hi"}]}`, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	if !strings.Contains(body, "data: ") || !strings.Contains(body, "Hello from local") {
		t.Fatalf("body: %s", body)
	}

	r := hub.Recent()[0]
	if !r.Stream || r.State != activity.StateDone || r.FirstTokenMs <= 0 {
		t.Fatalf("record: %+v", r)
	}
}

func TestAnthropicMessagesToLocalModel(t *testing.T) {
	_, hub, base := newTestGateway(t, testSettings())

	resp, body := do(t, "POST", base+"/v1/messages",
		`{"model":"tiny","max_tokens":32,"messages":[{"role":"user","content":"Hi"}]}`,
		map[string]string{"anthropic-version": "2023-06-01"})
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	if !strings.Contains(body, "Hello from local") {
		t.Fatalf("body: %s", body)
	}
	if r := hub.Recent()[0]; r.API != "anthropic" || r.Model != "tiny" {
		t.Fatalf("record: %+v", r)
	}
}

func TestUnknownModelIsAnError(t *testing.T) {
	_, hub, base := newTestGateway(t, testSettings())

	resp, _ := do(t, "POST", base+"/v1/chat/completions",
		`{"model":"nope","messages":[{"role":"user","content":"Hi"}]}`, nil)
	if resp.StatusCode < 400 {
		t.Fatalf("status %d", resp.StatusCode)
	}

	r := hub.Recent()[0]
	if r.State != activity.StateError || r.Model != "nope" || r.Error == "" {
		t.Fatalf("record: %+v", r)
	}
}

func TestRejectsForeignOriginsAndRebinding(t *testing.T) {
	_, _, base := newTestGateway(t, testSettings())

	if resp, _ := do(t, "GET", base+"/v1/models", "", map[string]string{"Origin": "https://evil.example"}); resp.StatusCode != 403 {
		t.Fatalf("foreign origin: %d", resp.StatusCode)
	}
	if resp, _ := do(t, "GET", base+"/v1/models", "", map[string]string{"Origin": "http://localhost:3000"}); resp.StatusCode != 200 {
		t.Fatalf("local origin: %d", resp.StatusCode)
	}
	if resp, _ := do(t, "GET", base+"/v1/models", "", map[string]string{"Host": "evil.example:4242"}); resp.StatusCode != 403 {
		t.Fatalf("rebinding host: %d", resp.StatusCode)
	}
	if resp, body := do(t, "GET", base+"/", "", nil); resp.StatusCode != 200 || !strings.Contains(body, "running") {
		t.Fatalf("root: %d %s", resp.StatusCode, body)
	}
}

func TestGatewayOnlyListensOnLoopback(t *testing.T) {
	g, _, base := newTestGateway(t, testSettings())
	for _, address := range []string{"0.0.0.0:0", "[::]:0", ":0", "192.0.2.1:0", "unresolvable.invalid:0"} {
		// Bypass Normalize to exercise the gateway's own binding decision.
		s := testSettings()
		s.Server.Address = address
		if err := g.Apply(s); err != nil {
			t.Fatal(err)
		}
		st := g.Status()
		if !st.Listening || !strings.HasPrefix(st.Address, "127.0.0.1:") || st.URL != base+"/v1" {
			t.Fatalf("listener for %q: %+v", address, st)
		}
	}
	if resp, _ := do(t, "GET", base+"/v1/models", "", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("local client without a token: %d", resp.StatusCode)
	}
	headers := map[string]string{"Authorization": "Bearer old-token", "Origin": "https://app.example"}
	if resp, _ := do(t, "GET", base+"/v1/models", "", headers); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("external origin with credentials: %d", resp.StatusCode)
	}
}

func TestApplyKeepsServingAndChangesAddress(t *testing.T) {
	g, _, base := newTestGateway(t, testSettings())

	s := testSettings()
	s.Providers = s.Providers[:1]
	s.Normalize()
	if err := g.Apply(s); err != nil {
		t.Fatal(err)
	}

	// Same address: the listener is reused and the new configuration served.
	resp, body := do(t, "GET", base+"/v1/models", "", nil)
	if resp.StatusCode != 200 || strings.Contains(body, "gpt-6-luna") || !strings.Contains(body, "tiny") {
		t.Fatalf("after apply: %d %s", resp.StatusCode, body)
	}

	if len(g.Status().Models) != 1 {
		t.Fatalf("models: %+v", g.Status().Models)
	}
}

func TestParseConfigTypes(t *testing.T) {
	s := testSettings()
	s.Normalize()

	cfg, err := parseConfig(s)
	if err != nil {
		t.Fatal(err)
	}
	defer cfg.Close()

	if _, err := cfg.Completer("gpt-6-luna"); err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.Completer("custom-thing"); err != nil {
		t.Fatalf("unknown IDs should be completers: %v", err)
	}
	if _, err := cfg.Embedder("text-embedding-3-small"); err != nil {
		t.Fatal(err)
	}
}

func TestServeAppAcceptsDesktopOrigin(t *testing.T) {
	g, _, _ := newTestGateway(t, testSettings())
	req := httptest.NewRequestWithContext(t.Context(), "GET", "/v1/models", nil)
	req.Header.Set("Origin", "wails://wingman")
	rec := httptest.NewRecorder()
	g.ServeApp(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("app page: %d", rec.Code)
	}
}
