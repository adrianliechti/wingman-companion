// Package activity records the requests the gateway serves: which model,
// how long it took, the tokens it used and how it ended.
package activity

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/adrianliechti/wingman/pkg/provider"
)

type State string

const (
	StateRunning State = "running"
	StateDone    State = "done"
	StateError   State = "error"
)

type Record struct {
	ID   uint64    `json:"id"`
	Time time.Time `json:"time"`

	Method string `json:"method"`
	Path   string `json:"path"`
	API    string `json:"api"` // openai, anthropic, gemini

	Model    string `json:"model,omitempty"`
	Provider string `json:"provider,omitempty"`
	Client   string `json:"client,omitempty"`
	Stream   bool   `json:"stream,omitempty"`

	State  State  `json:"state"`
	Status int    `json:"status,omitempty"`
	Error  string `json:"error,omitempty"`

	DurationMs   float64 `json:"duration_ms,omitempty"`
	FirstTokenMs float64 `json:"first_token_ms,omitempty"`

	InputTokens  int `json:"input_tokens,omitempty"`
	OutputTokens int `json:"output_tokens,omitempty"`
	CachedTokens int `json:"cached_tokens,omitempty"`
}

// Totals summarize every request since the app started.
type Totals struct {
	Requests     int `json:"requests"`
	Errors       int `json:"errors"`
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

type Hub struct {
	limit int
	seq   atomic.Uint64

	// Usage, when set, counts every finished request by day and model.
	Usage *Usage

	mu      sync.Mutex
	records []*Record // oldest first
	totals  Totals
	subs    map[chan Record]struct{}
}

func New(limit int) *Hub {
	return &Hub{limit: limit, subs: map[chan Record]struct{}{}}
}

// Recent returns copies of the retained records, newest first.
func (h *Hub) Recent() []Record {
	h.mu.Lock()
	defer h.mu.Unlock()

	result := make([]Record, 0, len(h.records))
	for i := len(h.records) - 1; i >= 0; i-- {
		result = append(result, *h.records[i])
	}
	return result
}

func (h *Hub) Totals() Totals {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.totals
}

func (h *Hub) Clear() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = nil
	h.totals = Totals{}
}

// Subscribe streams every new or updated record. Slow subscribers miss
// updates rather than blocking requests.
func (h *Hub) Subscribe() (<-chan Record, func()) {
	ch := make(chan Record, 256)

	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()

	return ch, func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
	}
}

func (h *Hub) add(r *Record) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.records = append(h.records, r)
	if len(h.records) > h.limit {
		h.records = h.records[len(h.records)-h.limit:]
	}
	h.totals.Requests++
	h.publishLocked(r)
}

func (h *Hub) update(r *Record, fn func(*Record)) {
	h.mu.Lock()
	defer h.mu.Unlock()

	before := *r
	fn(r)

	h.totals.InputTokens += r.InputTokens - before.InputTokens
	h.totals.OutputTokens += r.OutputTokens - before.OutputTokens
	if r.State == StateError && before.State != StateError {
		h.totals.Errors++
	}
	if before.State == StateRunning && r.State != StateRunning {
		h.Usage.Add(*r)
	}

	h.publishLocked(r)
}

func (h *Hub) publishLocked(r *Record) {
	for ch := range h.subs {
		select {
		case ch <- *r:
		default:
		}
	}
}

type contextKey struct{}

func fromContext(ctx context.Context) *Record {
	r, _ := ctx.Value(contextKey{}).(*Record)
	return r
}

// maxPeek bounds how much of a JSON body is buffered to read its model.
const maxPeek = 32 << 20

// Middleware records every API request.
func (h *Hub) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions || r.Method == http.MethodHead || !isAPI(r.URL.Path) || isModelList(r) {
			next.ServeHTTP(w, r)
			return
		}

		rec := &Record{
			ID:     h.seq.Add(1),
			Time:   time.Now(),
			Method: r.Method,
			Path:   r.URL.Path,
			API:    apiOf(r),
			Client: client(r),
			State:  StateRunning,
		}

		rec.Model = modelFromPath(r.URL.Path)
		if r.Method == http.MethodGet && (r.URL.Path == "/v1/realtime" || r.URL.Path == "/v1/realtime/translations") {
			rec.Stream = true
			rec.Model = r.URL.Query().Get("model")
		}
		if peek, ok := peekBody(r); ok {
			if rec.Model == "" {
				rec.Model = peek.Model
			}
			rec.Stream = peek.Stream || strings.Contains(r.URL.Path, ":streamGenerateContent")
		}

		h.add(rec)

		sw := &statusWriter{ResponseWriter: w}
		start := time.Now()

		defer func() {
			p := recover()

			h.update(rec, func(rec *Record) {
				rec.DurationMs = ms(time.Since(start))
				rec.Status = sw.status
				rec.Stream = rec.Stream || strings.HasPrefix(sw.Header().Get("Content-Type"), "text/event-stream")
				if rec.Status == 0 {
					rec.Status = http.StatusOK
				}
				switch {
				case p != nil:
					rec.State, rec.Status = StateError, http.StatusInternalServerError
					rec.Error = fmt.Sprint(p)
				case rec.Status >= 400:
					rec.State = StateError
					if rec.Error == "" {
						rec.Error = sw.errorMessage()
					}
				case rec.Error != "":
					// A stream can fail after the status was sent.
					rec.State = StateError
				default:
					rec.State = StateDone
				}
			})

			if p != nil {
				panic(p)
			}
		}()

		next.ServeHTTP(sw, r.WithContext(context.WithValue(r.Context(), contextKey{}, rec)))
	})
}

// Clients poll the model list; it would drown out the requests that matter.
func isModelList(r *http.Request) bool {
	return r.Method == http.MethodGet && (r.URL.Path == "/v1/models" || r.URL.Path == "/v1beta/models" || strings.HasPrefix(r.URL.Path, "/v1/models/") || strings.HasPrefix(r.URL.Path, "/v1beta/models/"))
}

func isAPI(path string) bool {
	return strings.HasPrefix(path, "/v1/") || strings.HasPrefix(path, "/v1beta/")
}

func apiOf(r *http.Request) string {
	p := r.URL.Path
	switch {
	case strings.HasPrefix(p, "/v1beta/") || strings.Contains(p, ":generateContent") || strings.Contains(p, ":streamGenerateContent"):
		return "gemini"
	case strings.HasPrefix(p, "/v1/messages") || r.Header.Get("anthropic-version") != "":
		return "anthropic"
	default:
		return "openai"
	}
}

func modelFromPath(path string) string {
	// Gemini: /v1beta/models/{model}:generateContent
	_, rest, ok := strings.Cut(path, "/models/")
	if !ok {
		return ""
	}
	model, _, _ := strings.Cut(rest, ":")
	if strings.Contains(model, "/") {
		return ""
	}
	return model
}

func client(r *http.Request) string {
	ua := r.UserAgent()
	if ua == "" {
		return ""
	}
	// Keep the product token: "OpenAI/Python 2.1.0" → "OpenAI/Python".
	if name, _, ok := strings.Cut(ua, " "); ok {
		ua = name
	}
	if len(ua) > 48 {
		ua = ua[:48]
	}
	return ua
}

type peeked struct {
	Model  string `json:"model"`
	Stream bool   `json:"stream"`
}

func peekBody(r *http.Request) (peeked, bool) {
	var p peeked

	if r.Body == nil || r.Method != http.MethodPost {
		return p, false
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return p, false
	}
	if r.Header.Get("Content-Encoding") != "" {
		return p, false
	}
	if r.ContentLength > maxPeek {
		return p, false
	}

	data, err := io.ReadAll(io.LimitReader(r.Body, maxPeek+1))
	rest := r.Body
	r.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(data), rest), rest}

	if err != nil || len(data) > maxPeek {
		return p, false
	}

	return p, json.Unmarshal(data, &p) == nil
}

type statusWriter struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer // first bytes of an error response
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if w.status >= 400 && w.body.Len() < 2048 {
		w.body.Write(b[:min(len(b), 2048-w.body.Len())])
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := w.ResponseWriter.(http.Hijacker); ok {
		if w.status == 0 {
			w.status = http.StatusSwitchingProtocols
		}
		return h.Hijack()
	}
	return nil, nil, errors.New("hijacking not supported")
}

func (w *statusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// errorMessage extracts the message from OpenAI, Anthropic and Gemini
// error bodies.
func (w *statusWriter) errorMessage() string {
	var body struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	data := w.body.Bytes()
	if json.Unmarshal(data, &body) == nil {
		var nested struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(body.Error, &nested) == nil && nested.Message != "" {
			return nested.Message
		}
		var text string
		if json.Unmarshal(body.Error, &text) == nil && text != "" {
			return text
		}
		if body.Message != "" {
			return body.Message
		}
	}
	return strings.TrimSpace(string(data))
}

// Completer records the model, latency and token usage of completions made
// while serving a request.
func (h *Hub) Completer(model, providerName string, next provider.Completer) provider.Completer {
	return &completer{hub: h, model: model, provider: providerName, next: next}
}

type completer struct {
	hub      *Hub
	model    string
	provider string
	next     provider.Completer
}

func (c *completer) Complete(ctx context.Context, messages []provider.Message, options *provider.CompleteOptions) iter.Seq2[*provider.Completion, error] {
	return func(yield func(*provider.Completion, error) bool) {
		rec := fromContext(ctx)
		start := time.Now()

		if rec != nil {
			c.hub.update(rec, func(r *Record) {
				r.Model = c.model
				r.Provider = c.provider
			})
		}

		var usage *provider.Usage
		first := true

		var failure error

		for completion, err := range c.next.Complete(ctx, messages, options) {
			if err != nil {
				failure = err
			}
			if completion != nil {
				usage = completion.AccumulateUsage(usage)

				if first && completion.Message != nil && len(completion.Message.Content) > 0 && rec != nil {
					first = false
					c.hub.update(rec, func(r *Record) {
						if r.FirstTokenMs == 0 {
							r.FirstTokenMs = ms(time.Since(start))
						}
					})
				}
			}
			if !yield(completion, err) {
				break
			}
		}

		if rec == nil {
			return
		}

		c.hub.update(rec, func(r *Record) {
			if usage != nil {
				// Wingman's InputTokens already includes cached tokens.
				r.InputTokens += usage.InputTokens
				r.OutputTokens += usage.OutputTokens
				r.CachedTokens += usage.CacheReadInputTokens
			}
			if failure != nil && !errors.Is(failure, context.Canceled) {
				r.Error = failure.Error()
			}
		})
	}
}

// Renderer identifies image requests in Activity and daily usage. The HTTP
// middleware records the duration and any generation error.
func (h *Hub) Renderer(model, providerName string, next provider.Renderer) provider.Renderer {
	return &renderer{hub: h, model: model, provider: providerName, next: next}
}

type renderer struct {
	hub             *Hub
	model, provider string
	next            provider.Renderer
}

func (r *renderer) Render(ctx context.Context, prompt string, opts *provider.RenderOptions) (*provider.Rendering, error) {
	if rec := fromContext(ctx); rec != nil {
		r.hub.update(rec, func(rec *Record) {
			rec.Model, rec.Provider = r.model, r.provider
		})
	}
	return r.next.Render(ctx, prompt, opts)
}

func ms(d time.Duration) float64 {
	return float64(d.Microseconds()) / 1000
}

// RecordInput attributes a non-generative request to the selected model,
// including requests that omitted the model ID.
func (h *Hub) RecordInput(ctx context.Context, model, providerName string, tokens int) {
	if rec := fromContext(ctx); rec != nil {
		h.update(rec, func(r *Record) {
			r.Model, r.Provider, r.InputTokens = model, providerName, tokens
		})
	}
}
