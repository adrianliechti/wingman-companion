package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"strconv"

	"github.com/adrianliechti/wingman-companion/pkg/activity"
	"github.com/adrianliechti/wingman-companion/pkg/local"
	engine "github.com/adrianliechti/wingman-engine"
	"github.com/adrianliechti/wingman/pkg/provider"
)

// Register the native Wingman providers so the usual model selection,
// request validation and response formats also work for local checkpoints.
type encoder struct {
	m   *local.Model
	hub *activity.Hub
}

func (e *encoder) Embed(ctx context.Context, texts []string, opts *provider.EmbedOptions) (*provider.Embedding, error) {
	in := engine.EmbedRequest{}
	if opts != nil && opts.Dimensions != nil {
		if *opts.Dimensions < 1 {
			return nil, provider.InvalidRequest(errors.New("dimensions must be positive"))
		}
		in.Dimensions = *opts.Dimensions
	}
	for _, text := range texts {
		in.Inputs = append(in.Inputs, engine.EmbeddingInput{Text: text})
	}
	out, err := e.m.Embed(ctx, in)
	e.hub.RecordInput(ctx, e.m.ID(), "Local", out.InputTokens)
	if err != nil {
		return nil, err
	}
	return &provider.Embedding{Model: e.m.ID(), Embeddings: out.Embeddings, Usage: &provider.Usage{InputTokens: out.InputTokens}}, nil
}

func (e *encoder) Rerank(ctx context.Context, query string, texts []string, opts *provider.RerankOptions) ([]provider.Ranking, error) {
	in := engine.RerankRequest{Query: query, Documents: texts}
	if opts != nil && opts.Limit != nil {
		in.TopN = *opts.Limit
	}
	out, err := e.m.Rerank(ctx, in)
	e.hub.RecordInput(ctx, e.m.ID(), "Local", out.InputTokens)
	if err != nil {
		return nil, err
	}
	results := make([]provider.Ranking, len(out.Results))
	for i, r := range out.Results {
		results[i] = provider.Ranking{Text: r.Document, Score: r.RelevanceScore}
	}
	return results, nil
}

// Wingman preserves the user's JSON state and instructions as jsontext.Value.
// The engine expects standard raw JSON, with ordered choices.
func decisionText(value any) any {
	if raw, ok := value.(jsontext.Value); ok {
		return json.RawMessage(raw)
	}
	return value
}

func decisionQuestion(src provider.DecisionQuestion) (engine.DecisionQuestion, error) {
	q := engine.DecisionQuestion{Instructions: decisionText(src.Instructions)}
	if _, ok := src.Instructions.([]provider.Content); ok {
		return q, errors.New("Jina Decision requires text instructions")
	}
	switch {
	case src.Noul != nil:
		q.Type = "noul"
		if src.Noul.True != nil || src.Noul.False != nil {
			q.Criteria = map[string]any{"true": src.Noul.True, "false": src.Noul.False}
		}
	case src.Choice != nil:
		// The marker for each choice depends on its position. A Go map
		// would sort the label "10" before "2".
		var b bytes.Buffer
		b.WriteByte('{')
		for i, opt := range src.Choice.Options {
			if i > 0 {
				b.WriteByte(',')
			}
			label, _ := json.Marshal(opt.Label)
			desc := opt.Description
			if opt.Value != nil {
				desc = fmt.Sprint(opt.Value)
				if opt.Description != nil && opt.Description != "" {
					desc = fmt.Sprint(desc, ": ", opt.Description)
				}
			}
			data, err := json.Marshal(desc)
			if err != nil {
				return q, err
			}
			b.Write(label)
			b.WriteByte(':')
			b.Write(data)
		}
		b.WriteByte('}')
		q.Type, q.Criteria = "choice", json.RawMessage(b.Bytes())
	case src.Score != nil:
		levels := append([]any(nil), src.Score.Levels...)
		for i, level := range levels {
			if i < len(src.Score.Labels) && src.Score.Labels[i] != "" {
				levels[i] = src.Score.Labels[i]
				if level != nil && level != "" {
					levels[i] = fmt.Sprint(levels[i], ": ", level)
				}
			} else if (level == nil || level == "") && i < len(src.Score.Values) {
				levels[i] = strconv.Itoa(src.Score.Values[i])
			}
		}
		q.Type, q.Criteria = "score", levels
	default:
		return q, errors.New("Jina Decision supports binary, choice and score questions")
	}
	return q, nil
}

func (e *encoder) Decide(ctx context.Context, input *provider.DecisionInput) (*provider.Decision, error) {
	if err := input.Validate(); err != nil {
		return nil, provider.InvalidRequest(err)
	}
	if len(input.Assets) > 0 {
		return nil, provider.InvalidRequest(errors.New("Jina Decision does not accept assets"))
	}
	for _, message := range input.Messages {
		for _, part := range message.Content {
			if part.File != nil || part.ToolResult != nil {
				return nil, provider.InvalidRequest(errors.New("Jina Decision requires text or JSON state"))
			}
		}
	}
	in := engine.DecisionRequest{State: decisionText(input.State), Questions: make(map[string]engine.DecisionQuestion)}
	for _, src := range input.Questions {
		q, err := decisionQuestion(src)
		if err != nil {
			return nil, provider.InvalidRequest(err)
		}
		in.Questions[src.ID] = q
	}
	out, err := e.m.Decide(ctx, in)
	e.hub.RecordInput(ctx, e.m.ID(), "Local", out.InputTokens)
	if err != nil {
		return nil, err
	}
	result := &provider.Decision{Model: e.m.ID(), Usage: &provider.Usage{InputTokens: out.InputTokens}}
	for _, q := range input.Questions {
		answer := provider.DecisionAnswer{ID: q.ID}
		v := out.Answers[q.ID]
		switch {
		case q.Noul != nil && v.Noul != nil:
			answer.Noul = &provider.NoulAnswer{Probability: *v.Noul}
		case q.Choice != nil && v.Type == "choice" && v.Confidence != nil:
			answer.Choice = &provider.ChoiceAnswer{Choice: v.Choice, Confidence: *v.Confidence, Probabilities: v.Probabilities}
		case q.Score != nil && v.Type == "score" && v.Confidence != nil:
			score := &provider.ScoreAnswer{Confidence: *v.Confidence}
			for i := range q.Score.Levels {
				value := i
				if i < len(q.Score.Values) {
					value = q.Score.Values[i]
				}
				p := v.Probabilities[strconv.Itoa(i)]
				score.Score += float64(value) * p
				score.Levels = append(score.Levels, provider.ScoreLevel{Value: value, Probability: p})
			}
			answer.Score = score
		default:
			return nil, errors.New("incomplete decision response")
		}
		result.Answers = append(result.Answers, answer)
	}
	return result, nil
}
