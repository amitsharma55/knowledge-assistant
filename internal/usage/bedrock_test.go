package usage

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	brtypes "github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
)

const gptoss = "openai.gpt-oss-20b-1:0"

type stubConverser struct {
	calls int
	out   *bedrockruntime.ConverseOutput
	err   error
}

func (s *stubConverser) Converse(_ context.Context, _ *bedrockruntime.ConverseInput, _ ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error) {
	s.calls++
	return s.out, s.err
}

func converseIn(text string) *bedrockruntime.ConverseInput {
	return &bedrockruntime.ConverseInput{
		ModelId: aws.String(gptoss),
		System:  []brtypes.SystemContentBlock{&brtypes.SystemContentBlockMemberText{Value: "rank these"}},
		Messages: []brtypes.Message{{
			Role:    brtypes.ConversationRoleUser,
			Content: []brtypes.ContentBlock{&brtypes.ContentBlockMemberText{Value: text}},
		}},
	}
}

func TestConverserRecordsExactUsage(t *testing.T) {
	stub := &stubConverser{out: &bedrockruntime.ConverseOutput{
		Usage: &brtypes.TokenUsage{InputTokens: aws.Int32(900), OutputTokens: aws.Int32(40)},
	}}
	c := Converser{Next: stub, Caller: "rerank", Prices: Prices{gptoss: {In: 1, Out: 2}}}
	ctx, tally := Start(context.Background(), "star", "u", "q", "q")

	out, err := c.Converse(ctx, converseIn("question and twenty chunks"))
	if err != nil || out != stub.out {
		t.Fatalf("Converse must return the wrapped result unchanged: out=%v err=%v", out, err)
	}
	calls := tally.Calls()
	if len(calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(calls))
	}
	got := calls[0]
	if got.Caller != "rerank" || got.Model != gptoss || got.InputTokens != 900 || got.OutputTokens != 40 {
		t.Fatalf("call = %+v", got)
	}
	if want := 900.0/1e6*1 + 40.0/1e6*2; got.CostUSD != want {
		t.Fatalf("cost = %v, want %v", got.CostUSD, want)
	}
	// System and user text both count toward the estimate.
	if want := Estimate(gptoss, "rank these"+"question and twenty chunks"); got.EstimatedInput != want {
		t.Fatalf("estimate = %d, want %d", got.EstimatedInput, want)
	}
}

func TestConverserPassesErrorsThroughUnrecorded(t *testing.T) {
	boom := errors.New("throttled")
	c := Converser{Next: &stubConverser{err: boom}, Caller: "rewrite"}
	ctx, tally := Start(context.Background(), "hr", "u", "q", "q")

	if _, err := c.Converse(ctx, converseIn("x")); err != boom {
		t.Fatalf("err = %v, want the original error unwrapped (callers already prefix it)", err)
	}
	if n := len(tally.Calls()); n != 0 {
		t.Fatalf("a failed call recorded %d usage rows, want 0", n)
	}
}

func TestConverserWithoutTallyIsPassthrough(t *testing.T) {
	stub := &stubConverser{out: &bedrockruntime.ConverseOutput{}}
	c := Converser{Next: stub, Caller: "classify"}
	if _, err := c.Converse(context.Background(), converseIn("x")); err != nil || stub.calls != 1 {
		t.Fatalf("passthrough failed: calls=%d err=%v", stub.calls, err)
	}
}

type stubInvoker struct {
	in  *bedrockruntime.InvokeModelInput
	out *bedrockruntime.InvokeModelOutput
	err error
}

func (s *stubInvoker) InvokeModel(_ context.Context, in *bedrockruntime.InvokeModelInput, _ ...func(*bedrockruntime.Options)) (*bedrockruntime.InvokeModelOutput, error) {
	s.in = in
	return s.out, s.err
}

func TestInvokerRecordsTitanTokenCount(t *testing.T) {
	// Titan v2 reports its input token count in the response body; that is
	// the exact figure, the request text only feeds the estimate.
	titan := "amazon.titan-embed-text-v2:0"
	stub := &stubInvoker{out: &bedrockruntime.InvokeModelOutput{
		Body: []byte(`{"embedding":[0.1,0.2],"inputTextTokenCount":12}`),
	}}
	inv := Invoker{Next: stub, Caller: "embed", Prices: Prices{titan: {In: 0.5}}}
	ctx, tally := Start(context.Background(), "coupa", "u", "q", "q")

	_, err := inv.InvokeModel(ctx, &bedrockruntime.InvokeModelInput{
		ModelId: aws.String(titan),
		Body:    []byte(`{"inputText":"what is the AVR deadline","dimensions":1024}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	calls := tally.Calls()
	if len(calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(calls))
	}
	got := calls[0]
	if got.Caller != "embed" || got.Model != titan || got.InputTokens != 12 || got.OutputTokens != 0 {
		t.Fatalf("call = %+v", got)
	}
	if want := Estimate(titan, "what is the AVR deadline"); got.EstimatedInput != want {
		t.Fatalf("estimate = %d, want %d", got.EstimatedInput, want)
	}
	if want := 12.0 / 1e6 * 0.5; got.CostUSD != want {
		t.Fatalf("cost = %v, want %v", got.CostUSD, want)
	}
}

func TestInvokerWithoutTallyIsPassthrough(t *testing.T) {
	// The indexer embeds through this too and never starts a tally.
	stub := &stubInvoker{out: &bedrockruntime.InvokeModelOutput{Body: []byte(`not json at all`)}}
	inv := Invoker{Next: stub, Caller: "embed"}
	out, err := inv.InvokeModel(context.Background(), &bedrockruntime.InvokeModelInput{ModelId: aws.String("m")})
	if err != nil || out != stub.out {
		t.Fatalf("passthrough failed: out=%v err=%v", out, err)
	}
}
