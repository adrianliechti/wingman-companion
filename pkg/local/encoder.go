package local

import (
	"context"
	"errors"
	"log/slog"

	engine "github.com/adrianliechti/wingman-engine"
	"github.com/adrianliechti/wingman/pkg/provider"
)

// Encoder and scoring requests share the same memory reservations, lifetime
// and cancellation rules as generation. Never return backend paths over HTTP.
func infer[In, Out any](ctx context.Context, lm *Model, task string, in In, run func(Engine, context.Context, In) (Out, error)) (Out, error) {
	var zero Out
	if lm.cfg.Task != task {
		return zero, provider.InvalidRequest(errors.New("unsupported model operation"))
	}
	err := lm.acquire(ctx)
	if err == nil {
		defer lm.release()
		var out Out
		out, err = run(lm.engine, ctx, in)
		if err == nil {
			return out, nil
		}
	}
	if errors.Is(err, engine.ErrInvalidRequest) {
		return zero, provider.InvalidRequest(err)
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrRemoved) {
		return zero, err
	}
	slog.Error("local inference failed", "model", lm.ID(), "error", err)
	return zero, &provider.ProviderError{Kind: provider.ErrorKindInternal, Message: "local inference failed. Check the model in General"}
}

func (lm *Model) Embed(ctx context.Context, in engine.EmbedRequest) (engine.EmbedResult, error) {
	return infer(ctx, lm, "embed", in, Engine.Embed)
}

func (lm *Model) Rerank(ctx context.Context, in engine.RerankRequest) (engine.RerankResult, error) {
	return infer(ctx, lm, "rerank", in, Engine.Rerank)
}

func (lm *Model) Decide(ctx context.Context, in engine.DecisionRequest) (engine.DecisionResult, error) {
	return infer(ctx, lm, "decide", in, Engine.Decide)
}
