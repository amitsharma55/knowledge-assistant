package anthropic

import (
	"context"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/example/knowledge-assistant/internal/rag"
	"github.com/example/knowledge-assistant/internal/usage"
)

// stubTransport answers every request with a canned SSE stream, standing in
// for api.anthropic.com.
type stubTransport struct{ body string }

func (s stubTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: 200,
		Header:     http.Header{"Content-Type": {"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(s.body)),
	}, nil
}

const sseAnswer = `event: message_start
data: {"type":"message_start","message":{"model":"claude-sonnet-5-5","usage":{"input_tokens":1500,"output_tokens":1}}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hello"}}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":42}}

event: message_stop
data: {"type":"message_stop"}

`

func stream(t *testing.T, ctx context.Context) string {
	t.Helper()
	c := &Client{
		APIKey: "k", Model: "claude-sonnet-5-5",
		HTTP:   &http.Client{Transport: stubTransport{sseAnswer}},
		Prices: usage.Prices{"claude-sonnet-5-5": {In: 2, Out: 10}},
	}
	out := make(chan rag.StreamEvent, 8)
	if err := c.Stream(ctx, rag.Prompt{System: "be brief", User: "hi"}, out); err != nil {
		t.Fatalf("stream: %v", err)
	}
	close(out)
	var text string
	for e := range out {
		text += e.Data.(string)
	}
	return text
}

func TestStreamRecordsAnswerUsage(t *testing.T) {
	ctx, tally := usage.Start(context.Background(), "star", "q1", "hi")
	if got := stream(t, ctx); got != "Hello" {
		t.Fatalf("tokens = %q, want Hello", got)
	}
	calls := tally.Calls()
	if len(calls) != 1 {
		t.Fatalf("calls = %+v, want one", calls)
	}
	c := calls[0]
	// Output comes from message_delta, not message_start's placeholder 1.
	if c.Caller != "answer" || c.Model != "claude-sonnet-5-5" || c.InputTokens != 1500 || c.OutputTokens != 42 {
		t.Fatalf("call = %+v, want answer/claude-sonnet-5-5 with 1500 in, 42 out", c)
	}
	if want := 1500/1e6*2 + 42/1e6*10; math.Abs(c.CostUSD-want) > 1e-12 {
		t.Fatalf("cost = %v, want %v", c.CostUSD, want)
	}
	if c.EstimatedInput <= 0 {
		t.Fatalf("estimatedInput = %d, want the pre-send estimate recorded", c.EstimatedInput)
	}
}

func TestStreamWithoutTallyRecordsNothing(t *testing.T) {
	if got := stream(t, context.Background()); got != "Hello" {
		t.Fatalf("tokens = %q, want Hello", got)
	}
}
