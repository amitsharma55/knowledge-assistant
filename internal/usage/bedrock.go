package usage

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	brtypes "github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
)

// ConverseAPI and InvokeAPI are the one-method slices of the Bedrock Runtime
// client that rewrite, classify, rerank and embed already take. The wrappers
// below implement the same methods, so those callers don't change.
type ConverseAPI interface {
	Converse(ctx context.Context, in *bedrockruntime.ConverseInput, opts ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error)
}

type InvokeAPI interface {
	InvokeModel(ctx context.Context, in *bedrockruntime.InvokeModelInput, opts ...func(*bedrockruntime.Options)) (*bedrockruntime.InvokeModelOutput, error)
}

// Converser meters a Converse client. With no tally on the context it is a
// bare passthrough -- no estimate, no price lookup -- so it is safe to wrap
// unconditionally. Errors pass through untouched: the callers already prefix
// them, and a failed call has no usage to record.
type Converser struct {
	Next   ConverseAPI
	Caller string // rewrite | classify | rerank
	Prices Prices
	Log    *slog.Logger
}

func (c Converser) Converse(ctx context.Context, in *bedrockruntime.ConverseInput, opts ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error) {
	if From(ctx) == nil {
		return c.Next.Converse(ctx, in, opts...)
	}
	model := aws.ToString(in.ModelId)
	estimate := Estimate(model, converseText(in))
	start := time.Now()
	out, err := c.Next.Converse(ctx, in, opts...)
	if err != nil {
		return out, err
	}
	var tokIn, tokOut int
	if out.Usage != nil {
		tokIn, tokOut = int(aws.ToInt32(out.Usage.InputTokens)), int(aws.ToInt32(out.Usage.OutputTokens))
	}
	Add(ctx, Call{
		Caller: c.Caller, Model: model, EstimatedInput: estimate,
		InputTokens: tokIn, OutputTokens: tokOut,
		CostUSD:    c.Prices.CostOrWarn(c.Log, model, tokIn, tokOut),
		DurationMs: time.Since(start).Milliseconds(),
	})
	return out, nil
}

func converseText(in *bedrockruntime.ConverseInput) string {
	var b strings.Builder
	for _, s := range in.System {
		if t, ok := s.(*brtypes.SystemContentBlockMemberText); ok {
			b.WriteString(t.Value)
		}
	}
	for _, m := range in.Messages {
		for _, c := range m.Content {
			if t, ok := c.(*brtypes.ContentBlockMemberText); ok {
				b.WriteString(t.Value)
			}
		}
	}
	return b.String()
}

// Invoker meters InvokeModel for Titan text embeddings, whose response body
// carries the exact input token count (inputTextTokenCount). Same passthrough
// rule as Converser: the indexer embeds through this and never has a tally.
type Invoker struct {
	Next   InvokeAPI
	Caller string // embed
	Prices Prices
	Log    *slog.Logger
}

func (v Invoker) InvokeModel(ctx context.Context, in *bedrockruntime.InvokeModelInput, opts ...func(*bedrockruntime.Options)) (*bedrockruntime.InvokeModelOutput, error) {
	if From(ctx) == nil {
		return v.Next.InvokeModel(ctx, in, opts...)
	}
	model := aws.ToString(in.ModelId)
	var req struct {
		InputText string `json:"inputText"`
	}
	_ = json.Unmarshal(in.Body, &req) // estimate only; an unreadable body estimates 0
	estimate := Estimate(model, req.InputText)

	start := time.Now()
	out, err := v.Next.InvokeModel(ctx, in, opts...)
	if err != nil {
		return out, err
	}
	var resp struct {
		InputTextTokenCount int `json:"inputTextTokenCount"`
	}
	_ = json.Unmarshal(out.Body, &resp) // the embedder decodes and validates the body itself
	Add(ctx, Call{
		Caller: v.Caller, Model: model, EstimatedInput: estimate,
		InputTokens: resp.InputTextTokenCount,
		CostUSD:     v.Prices.CostOrWarn(v.Log, model, resp.InputTextTokenCount, 0),
		DurationMs:  time.Since(start).Milliseconds(),
	})
	return out, nil
}
