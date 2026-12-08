package bedrock

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	brtypes "github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"

	"github.com/example/knowledge-assistant/internal/rag"
	"github.com/example/knowledge-assistant/internal/usage"
	"github.com/example/knowledge-assistant/services/chat-api/internal/anthropic"
)

// Claude streams answers from Claude on Bedrock (KA_LLM_MODE=bedrock). It is
// the AWS twin of anthropic.Client: same prompt shape, same token events, but
// billed and metered through Bedrock, authorized by the pod role instead of an
// API key, and with prompts that never leave the AWS account.
//
// Each completion adds its exact Bedrock token usage to the request's
// usage tally, if metering is on.
type Claude struct {
	Model     string // Bedrock model or inference-profile id
	MaxTokens int    // 0 -> 1024, matching anthropic.Client
	// ContextLimit is the model's input context in tokens; 0 disables the
	// near-limit check. NearLimitFraction (0 -> 0.8) of it flags the query.
	ContextLimit      int
	NearLimitFraction float64
	Prices            usage.Prices
	Log               *slog.Logger

	api     streamer
	counter counter
}

// NewClaude wires c to a real Bedrock client.
func NewClaude(client *bedrockruntime.Client, c Claude) *Claude {
	c.api = sdkStreamer{client}
	c.counter = client
	return &c
}

// eventStream is the part of the SDK's ConverseStreamEventStream we use, so a
// test can replay canned events.
type eventStream interface {
	Events() <-chan brtypes.ConverseStreamOutput
	Err() error
	Close() error
}

type streamer interface {
	ConverseStream(ctx context.Context, in *bedrockruntime.ConverseStreamInput) (eventStream, error)
}

type counter interface {
	CountTokens(ctx context.Context, in *bedrockruntime.CountTokensInput, opts ...func(*bedrockruntime.Options)) (*bedrockruntime.CountTokensOutput, error)
}

type sdkStreamer struct{ c *bedrockruntime.Client }

func (s sdkStreamer) ConverseStream(ctx context.Context, in *bedrockruntime.ConverseStreamInput) (eventStream, error) {
	out, err := s.c.ConverseStream(ctx, in)
	if err != nil {
		return nil, err
	}
	return out.GetStream(), nil
}

// exactCountAbove is the share of ContextLimit past which the cheap estimate
// is replaced by an exact CountTokens call. Below it the estimate cannot be
// wrong enough to matter, and normal queries skip the extra round trip.
const exactCountAbove = 0.7

func (c *Claude) Stream(ctx context.Context, prompt rag.Prompt, out chan<- rag.StreamEvent) error {
	maxTok := c.MaxTokens
	if maxTok == 0 {
		maxTok = 1024
	}
	system := []brtypes.SystemContentBlock{}
	if prompt.System != "" {
		system = append(system, &brtypes.SystemContentBlockMemberText{Value: prompt.System})
	}
	var msgs []brtypes.Message
	var text strings.Builder
	text.WriteString(prompt.System)
	for _, t := range anthropic.Messages(prompt) {
		msgs = append(msgs, brtypes.Message{
			Role:    brtypes.ConversationRole(t.Role),
			Content: []brtypes.ContentBlock{&brtypes.ContentBlockMemberText{Value: t.Content}},
		})
		text.WriteString(t.Content)
	}

	estimate := usage.Estimate(c.Model, text.String())
	c.checkLimit(ctx, estimate, system, msgs)

	start := time.Now()
	es, err := c.api.ConverseStream(ctx, &bedrockruntime.ConverseStreamInput{
		ModelId:         aws.String(c.Model),
		System:          system,
		Messages:        msgs,
		InferenceConfig: &brtypes.InferenceConfiguration{MaxTokens: aws.Int32(int32(maxTok))},
	})
	if err != nil {
		return fmt.Errorf("bedrock: claude converse stream %s: %w", c.Model, err)
	}
	defer es.Close()

	for ev := range es.Events() {
		switch e := ev.(type) {
		case *brtypes.ConverseStreamOutputMemberContentBlockDelta:
			d, ok := e.Value.Delta.(*brtypes.ContentBlockDeltaMemberText)
			if !ok || d.Value == "" {
				continue
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case out <- rag.StreamEvent{Type: "token", Data: d.Value}:
			}
		case *brtypes.ConverseStreamOutputMemberMetadata:
			// Usage comes in this last event, after every text delta.
			if u := e.Value.Usage; u != nil {
				in, outTok := int(aws.ToInt32(u.InputTokens)), int(aws.ToInt32(u.OutputTokens))
				usage.Add(ctx, usage.Call{
					Caller: "answer", Model: c.Model, EstimatedInput: estimate,
					InputTokens: in, OutputTokens: outTok,
					CostUSD:    c.Prices.CostOrWarn(c.Log, c.Model, in, outTok),
					DurationMs: time.Since(start).Milliseconds(),
				})
			}
		}
	}
	if err := es.Err(); err != nil {
		return fmt.Errorf("bedrock: claude stream %s: %w", c.Model, err)
	}
	return nil
}

// checkLimit flags the query when its prompt nears the context limit. It never
// blocks: KA_MAX_CONTEXT already bounds the prompt, so reaching this means
// misconfiguration worth an alarm, not a refused answer.
func (c *Claude) checkLimit(ctx context.Context, estimate int, system []brtypes.SystemContentBlock, msgs []brtypes.Message) {
	if c.ContextLimit <= 0 || usage.From(ctx) == nil {
		return
	}
	limit := float64(c.ContextLimit)
	tokens := estimate
	if float64(estimate) > exactCountAbove*limit {
		res, err := c.counter.CountTokens(ctx, &bedrockruntime.CountTokensInput{
			ModelId: aws.String(c.Model),
			Input: &brtypes.CountTokensInputMemberConverse{Value: brtypes.ConverseTokensRequest{
				System: system, Messages: msgs,
			}},
		})
		if err == nil && res.InputTokens != nil {
			tokens = int(*res.InputTokens)
		} else {
			c.logger().Warn("bedrock: CountTokens failed; using the estimate", "model", c.Model, "err", err)
		}
	}
	frac := c.NearLimitFraction
	if frac == 0 {
		frac = 0.8
	}
	if float64(tokens) >= frac*limit {
		usage.MarkNearLimit(ctx)
	}
}

func (c *Claude) logger() *slog.Logger {
	if c.Log != nil {
		return c.Log
	}
	return slog.Default()
}
