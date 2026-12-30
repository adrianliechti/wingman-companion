package gateway

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/adrianliechti/wingman-companion/pkg/local"
	engine "github.com/adrianliechti/wingman-engine"
	"github.com/adrianliechti/wingman/pkg/policy"
	"github.com/adrianliechti/wingman/pkg/provider"
	"github.com/adrianliechti/wingman/server"
	"github.com/adrianliechti/wingman/server/openai/embeddings"
	"github.com/adrianliechti/wingman/server/openai/shared"
	"github.com/go-chi/chi/v5"
)

// Extend only routes with a local encoder. Attach below Wingman's auth,
// decompression and other middleware, keeping the original handler for
// remote providers and standard rerank and decision requests.
func attachEncoderInputs(srv *server.Server, models []local.Config) {
	paths := map[string]bool{}
	for _, m := range models {
		switch m.Task {
		case "embed":
			paths["/v1/embeddings"] = true
		case "rerank":
			paths["/v1/rerank"] = true
		case "decide":
			paths["/v1/decisions"] = true
		}
	}
	mux, ok := srv.Handler.(chi.Router)
	if !ok || len(paths) == 0 {
		return
	}
	// The new exact routes take precedence over the mounted /v1 router.
	// Walk includes the root middleware, which the mux already runs.
	root := len(mux.Middlewares())
	chi.Walk(mux, func(method, path string, next http.Handler, stack ...func(http.Handler) http.Handler) error {
		if method == http.MethodPost && paths[path] {
			mux.With(stack[root:]...).Post(path, encoderInputs(srv, next))
		}
		return nil
	})
}

func encoderInputs(srv *server.Server, next http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		const maxBody = 32 << 20
		body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
		if err != nil {
			shared.WriteError(w, http.StatusBadRequest, err)
			return
		}
		if len(body) > maxBody {
			shared.WriteError(w, http.StatusRequestEntityTooLarge, errors.New("encoder input exceeds 32 MiB"))
			return
		}
		var req struct {
			Input     jsontext.Value `json:"input"`
			Texts     jsontext.Value `json:"texts"`
			Model     string         `json:"model"`
			State     jsontext.Value `json:"state"`
			Documents jsontext.Value `json:"documents"`
		}
		if err := jsonv2.Unmarshal(body, &req); err != nil {
			shared.WriteError(w, http.StatusBadRequest, err)
			return
		}
		var e *encoder
		var call func(*encoder, context.Context, []byte) (any, error)
		switch {
		case path == "/v1/embeddings":
			p, _ := srv.Embedder(req.Model)
			e, _ = p.(*encoder)
			call = (*encoder).embedInputs
		case path == "/v1/rerank" && req.Documents != nil:
			p, _ := srv.Reranker(req.Model)
			e, _ = p.(*encoder)
			call = (*encoder).rerankDocuments
		case path == "/v1/decisions" && req.State != nil:
			_, p, _ := srv.Decider(req.Model)
			e, _ = p.(*encoder)
			call = (*encoder).decideState
		}
		if e == nil {
			r.Body = io.NopCloser(bytes.NewReader(body))
			next.ServeHTTP(w, r)
			return
		}
		if err := srv.Policy.Verify(r.Context(), policy.ResourceModel, e.m.ID(), policy.ActionAccess); err != nil {
			shared.WriteError(w, http.StatusNotFound, shared.ModelNotFound(e.m.ID()))
			return
		}
		if (path == "/v1/decisions" && req.Input != nil) || (path == "/v1/rerank" && req.Texts != nil) {
			shared.WriteError(w, http.StatusBadRequest, errors.New("use a single input format"))
			return
		}
		resp, err := call(e, r.Context(), body)
		if err != nil {
			shared.WriteError(w, provider.CodeFromError(err, http.StatusBadRequest), err)
			return
		}
		shared.WriteJson(w, resp)
	}
}

// Never fetch URLs or read file paths supplied in embedding inputs. Bound
// the decoded pixel count across every image and frame in the batch.
func inlineImage(s string, pixels *int) (image.Image, error) {
	header, payload, ok := strings.Cut(s, ",")
	if !ok || !strings.HasPrefix(header, "data:image/") || !strings.HasSuffix(header, ";base64") {
		return nil, errors.New("expected a base64 image data URL")
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return nil, err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 32768 || cfg.Height > 32768 || cfg.Width > *pixels/cfg.Height {
		return nil, errors.New("image exceeds pixel budget")
	}
	*pixels -= cfg.Width * cfg.Height
	img, _, err := image.Decode(bytes.NewReader(data))
	return img, err
}

func parsePart(raw jsontext.Value, pixels *int) (engine.EmbeddingInput, error) {
	var in engine.EmbeddingInput
	if raw.Kind() == '"' {
		err := jsonv2.Unmarshal(raw, &in.Text)
		return in, err
	}
	var part struct {
		Text  *string   `json:"text"`
		Image *string   `json:"image"`
		Video []string  `json:"video"`
		FPS   float64   `json:"fps"`
		Audio []float32 `json:"audio"`
	}
	if err := jsonv2.Unmarshal(raw, &part, jsonv2.RejectUnknownMembers(true)); err != nil {
		return in, err
	}
	if part.Text == nil && part.Image == nil && len(part.Video) == 0 && len(part.Audio) == 0 {
		return in, errors.New("expected text, image, video or audio input")
	}
	if part.Text != nil {
		in.Text = *part.Text
	}
	if part.Image != nil {
		img, err := inlineImage(*part.Image, pixels)
		if err != nil {
			return in, err
		}
		in.Image = img
	}
	for _, s := range part.Video {
		frame, err := inlineImage(s, pixels)
		if err != nil {
			return in, err
		}
		in.Video = append(in.Video, frame)
	}
	in.FPS, in.Audio = part.FPS, part.Audio
	return in, nil
}

func (e *encoder) embedInputs(ctx context.Context, body []byte) (any, error) {
	var req struct {
		Input      jsontext.Value `json:"input"`
		Task       string         `json:"task"`
		PromptName string         `json:"prompt_name"`
		Dimensions *int           `json:"dimensions"`
		Format     string         `json:"encoding_format"`
	}
	if err := jsonv2.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	if req.Format != "" && req.Format != "float" && req.Format != "base64" {
		return nil, errors.New("encoding_format must be float or base64")
	}
	in := engine.EmbedRequest{Task: req.Task, PromptName: req.PromptName}
	if req.Dimensions != nil {
		if *req.Dimensions <= 0 {
			return nil, errors.New("dimensions must be positive")
		}
		in.Dimensions = *req.Dimensions
	}
	values := []jsontext.Value{req.Input}
	if req.Input.Kind() == '[' {
		if err := jsonv2.Unmarshal(req.Input, &values); err != nil {
			return nil, err
		}
	}
	if len(values) == 0 || req.Input == nil {
		return nil, errors.New("input is required")
	}
	pixels := 64 << 20
	for i, raw := range values {
		var item engine.EmbeddingInput
		if raw.Kind() == '[' {
			var parts []jsontext.Value
			if err := jsonv2.Unmarshal(raw, &parts); err != nil || len(parts) == 0 {
				return nil, fmt.Errorf("input %d needs at least one part", i)
			}
			for _, v := range parts {
				p, err := parsePart(v, &pixels)
				if err != nil {
					return nil, err
				}
				item.Parts = append(item.Parts, p)
			}
		} else {
			var err error
			item, err = parsePart(raw, &pixels)
			if err != nil {
				return nil, fmt.Errorf("input %d: %w", i, err)
			}
		}
		in.Inputs = append(in.Inputs, item)
	}
	out, err := e.m.Embed(ctx, in)
	e.hub.RecordInput(ctx, e.m.ID(), "Local", out.InputTokens)
	if err != nil {
		return nil, err
	}
	resp := embeddings.EmbeddingList{Model: e.m.ID(), Object: "list", Usage: &embeddings.Usage{PromptTokens: out.InputTokens, TotalTokens: out.InputTokens}}
	for i, v := range out.Embeddings {
		item := embeddings.Embedding{Index: i, Object: "embedding", Embedding: v}
		if req.Format == "base64" {
			data, err := binary.Append(nil, binary.LittleEndian, v)
			if err != nil {
				return nil, err
			}
			item.Embedding = base64.StdEncoding.EncodeToString(data)
		}
		resp.Data = append(resp.Data, item)
	}
	return resp, nil
}

func (e *encoder) rerankDocuments(ctx context.Context, body []byte) (any, error) {
	var req struct {
		Query            string           `json:"query"`
		Documents        []jsontext.Value `json:"documents"`
		TopN             int              `json:"top_n"`
		Instruction      string           `json:"instruction"`
		ReturnDocuments  *bool            `json:"return_documents"`
		ReturnEmbeddings bool             `json:"return_embeddings"`
	}
	if err := jsonv2.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	in := engine.RerankRequest{Query: req.Query, Instruction: req.Instruction, TopN: req.TopN, ReturnEmbeddings: req.ReturnEmbeddings}
	for i, doc := range req.Documents {
		var d struct {
			Text *string `json:"text"`
		}
		var target any = &d
		if doc.Kind() == '"' {
			target = &d.Text
		}
		if err := jsonv2.Unmarshal(doc, target); err != nil || d.Text == nil {
			return nil, fmt.Errorf("document %d must contain text", i)
		}
		in.Documents = append(in.Documents, *d.Text)
	}
	if len(in.Documents) == 0 || strings.TrimSpace(in.Query) == "" {
		return nil, errors.New("query and documents are required")
	}
	out, err := e.m.Rerank(ctx, in)
	e.hub.RecordInput(ctx, e.m.ID(), "Local", out.InputTokens)
	if err != nil {
		return nil, err
	}
	results := make([]map[string]any, 0, len(out.Results))
	for _, v := range out.Results {
		row := map[string]any{"index": v.Index, "relevance_score": v.RelevanceScore}
		if req.ReturnDocuments == nil || *req.ReturnDocuments {
			row["document"] = map[string]string{"text": v.Document}
		}
		if len(v.Embedding) > 0 {
			row["embedding"] = v.Embedding
		}
		results = append(results, row)
	}
	return map[string]any{"model": e.m.ID(), "results": results, "usage": map[string]int{"total_tokens": out.InputTokens}}, nil
}

func (e *encoder) decideState(ctx context.Context, body []byte) (any, error) {
	var in engine.DecisionRequest
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, err
	}
	if len(in.Questions) == 0 {
		return nil, errors.New("questions are required")
	}
	out, err := e.m.Decide(ctx, in)
	e.hub.RecordInput(ctx, e.m.ID(), "Local", out.InputTokens)
	if err != nil {
		return nil, err
	}
	answers := make(map[string]any, len(out.Answers))
	for key, v := range out.Answers {
		switch v.Type {
		case "noul":
			answers[key] = map[string]any{"noul": v.Noul}
		case "choice":
			answers[key] = map[string]any{"choice": v.Choice, "probabilities": v.Probabilities, "confidence": v.Confidence}
		case "score":
			p := make([]float64, len(v.Probabilities))
			legend := make([]jsontext.Value, len(p))
			for i := range p {
				id := strconv.Itoa(i)
				p[i], legend[i] = v.Probabilities[id], jsontext.Value(v.Legend[id])
			}
			answers[key] = map[string]any{"score": v.Score, "probabilities": p, "confidence": v.Confidence, "legend": legend}
		}
	}
	return map[string]any{"model": e.m.ID(), "answers": answers, "usage": map[string]int{"total_tokens": out.InputTokens}}, nil
}
