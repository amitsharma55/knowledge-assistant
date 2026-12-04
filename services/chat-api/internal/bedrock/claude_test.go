package bedrock

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	brtypes "github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"

	"github.com/example/knowledge-assistant/internal/rag"
	"github.com/example/knowledge-assistant/internal/usage"
)

const testModel = "us.anthropic.claude-sonnet-5-5"

type stubEvents struct {
	ch     chan brtypes.ConverseStreamOutput
	err    error
	closed bool
}

func (s *stubEvents) Events() <-chan brtypes.ConverseStreamOutput { return s.ch }
func (s *stubEvents) Err() error                                  { return s.err }
func (s *stubEvents) Close() error                                { s.closed = true; return nil }

// stubStreamer replays canned events. Like the SDK's stream, the channel is
// closed after the last event and Err reports any failure afterwards.
type stubStreamer struct {
	in        *bedrockruntime.ConverseStreamInput
	events    []brtypes.ConverseStreamOutput
	streamErr error // set on the stream after the events, as a mid-stream failure
	startErr  error // returned by ConverseStream itself
	es        *stubEvents
}

func (s *stubStreamer) ConverseStream(_ context.Context, in *bedrockruntime.ConverseStreamInput) (eventStream, error) {
	s.in = in
	if s.startErr != nil {
		return nil, s.startErr
	}
	ch := make(chan brtypes.ConverseStreamOutput, len(s.events))
	for _, e := range s.events {
		ch <- e
	}
	close(ch)
	s.es = &stubEvents{ch: ch, err: s.streamErr}
	return s.es, nil
}

type stubCounter struct {
	calls  int
	tokens int32
	err    error
}

func (s *stubCounter) CountTokens(_ context.Context, _ *bedrockruntime.CountTokensInput, _ ...func(*bedrockruntime.Options)) (*bedrockruntime.CountTokensOutput, error) {
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	return &bedrockruntime.CountTokensOutput{InputTokens: aws.Int32(s.tokens)}, nil
}

func delta(text string) brtypes.ConverseStreamOutput {
	return &brtypes.ConverseStreamOutputMemberContentBlockDelta{
		Value: brtypes.ContentBlockDeltaEvent{Delta: &brtypes.ContentBlockDeltaMemberText{Value: text}},
	}
}

func metadata(in, out int32) brtypes.ConverseStreamOutput {
	return &brtypes.ConverseStreamOutputMemberMetadata{
		Value: brtypes.ConverseStreamMetadataEvent{Usage: &brtypes.TokenUsage{InputTokens: aws.Int32(in), OutputTokens: aws.Int32(out)}},
	}
}

// answerEvents is a normal completion: text deltas, then the stop, then the
// metadata event that carries usage -- which arrives after the last delta.
func answerEvents() []brtypes.ConverseStreamOutput {
	return []brtypes.ConverseStreamOutput{
		&brtypes.ConverseStreamOutputMemberMessageStart{},
		delta("Hel"),
		delta("lo"),
		&brtypes.ConverseStreamOutputMemberMessageStop{},
		metadata(1200, 70),
	}
}

func collect(t *testing.T, c *Claude, ctx context.Context, p rag.Prompt) ([]string, error) {
	t.Helper()
	out := make(chan rag.StreamEvent, 64)
	err := c.Stream(ctx, p, out)
	close(out)
	var toks []string
	for e := range out {
		if e.Type != "token" {
			t.Fatalf("unexpected event type %q", e.Type)
		}
		toks = append(toks, e.Data.(string))
	}
	return toks, err
}

func TestClaudeStreamsTextDeltasInOrder(t *testing.T) {
	s := &stubStreamer{events: answerEvents()}
	c := &Claude{Model: testModel, api: s, counter: &stubCounter{}}

	toks, err := collect(t, c, context.Background(), rag.Prompt{System: "sys", User: "q"})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if strings.Join(toks, "|") != "Hel|lo" {
		t.Fatalf("tokens = %v, want [Hel lo]", toks)
	}
	if !s.es.closed {
		t.Fatal("the event stream must be closed")
	}
}

func TestClaudeSendsSystemModelAndAlternatingTurns(t *testing.T) {
	s := &stubStreamer{events: answerEvents()}
	c := &Claude{Model: testModel, MaxTokens: 512, api: s, counter: &stubCounter{}}

	_, err := collect(t, c, context.Background(), rag.Prompt{
		System: "be brief",
		// Starts on assistant: dropped, same rule as the direct Anthropic client.
		History: []rag.Turn{{Role: "assistant", Content: "hi"}, {Role: "user", Content: "fields?"}, {Role: "assistant", Content: "which?"}},
		User:    "AVR",
	})
	if err != nil {
		t.Fatal(err)
	}
	if aws.ToString(s.in.ModelId) != testModel {
		t.Fatalf("model = %q", aws.ToString(s.in.ModelId))
	}
	if got := aws.ToInt32(s.in.InferenceConfig.MaxTokens); got != 512 {
		t.Fatalf("max tokens = %d, want 512", got)
	}
	if sys, ok := s.in.System[0].(*brtypes.SystemContentBlockMemberText); !ok || sys.Value != "be brief" {
		t.Fatalf("system = %#v", s.in.System)
	}
	var roles []string
	for _, m := range s.in.Messages {
		roles = append(roles, string(m.Role))
	}
	if strings.Join(roles, ",") != "user,assistant,user" {
		t.Fatalf("roles = %v, want user,assistant,user", roles)
	}
	last := s.in.Messages[2].Content[0].(*brtypes.ContentBlockMemberText)
	if last.Value != "AVR" {
		t.Fatalf("last turn = %q, want the current question", last.Value)
	}
}

func TestClaudeRecordsUsageFromMetadata(t *testing.T) {
	prices := usage.Prices{testModel: {In: 3, Out: 15}}
	c := &Claude{Model: testModel, Prices: prices, api: &stubStreamer{events: answerEvents()}, counter: &stubCounter{}}
	ctx, tally := usage.Start(context.Background(), "star", "u", "q-1", "q")

	if _, err := collect(t, c, ctx, rag.Prompt{System: "sys", User: "a question"}); err != nil {
		t.Fatal(err)
	}
	calls := tally.Calls()
	if len(calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(calls))
	}
	got := calls[0]
	if got.Caller != "answer" || got.Model != testModel || got.InputTokens != 1200 || got.OutputTokens != 70 {
		t.Fatalf("call = %+v", got)
	}
	if want := 1200.0/1e6*3 + 70.0/1e6*15; got.CostUSD != want {
		t.Fatalf("cost = %v, want %v", got.CostUSD, want)
	}
	if got.EstimatedInput <= 0 {
		t.Fatal("the pre-flight estimate should be recorded next to the actual count")
	}
}

func TestClaudeReturnsWrappedErrors(t *testing.T) {
	boom := errors.New("throttled")
	for name, s := range map[string]*stubStreamer{
		"start fails":      {startErr: boom},
		"stream fails mid": {events: []brtypes.ConverseStreamOutput{delta("par")}, streamErr: boom},
	} {
		t.Run(name, func(t *testing.T) {
			c := &Claude{Model: testModel, api: s, counter: &stubCounter{}}
			_, err := collect(t, c, context.Background(), rag.Prompt{User: "q"})
			if !errors.Is(err, boom) {
				t.Fatalf("err = %v, want it to wrap %v", err, boom)
			}
			if !strings.Contains(err.Error(), "bedrock") {
				t.Fatalf("err = %q, want a bedrock prefix", err)
			}
		})
	}
}

func TestClaudeCountsExactlyOnlyNearTheLimit(t *testing.T) {
	// The exact CountTokens call is a round trip, so it only runs once the
	// cheap estimate passes 70% of the context limit. Over the near-limit
	// fraction the query is flagged, never blocked.
	long := strings.Repeat("x", 3000) // ~857 tokens at 3.5 chars/token

	for _, tc := range []struct {
		name      string
		user      string
		counted   int32
		countErr  error
		wantCalls int
		wantNear  bool
	}{
		{name: "short prompt skips count", user: "hi", wantCalls: 0},
		{name: "long prompt under fraction", user: long, counted: 700, wantCalls: 1},
		{name: "long prompt over fraction", user: long, counted: 900, wantCalls: 1, wantNear: true},
		{name: "count error falls back to estimate", user: long, countErr: errors.New("nope"), wantCalls: 1, wantNear: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			counter := &stubCounter{tokens: tc.counted, err: tc.countErr}
			c := &Claude{Model: testModel, ContextLimit: 1000, NearLimitFraction: 0.8,
				api: &stubStreamer{events: answerEvents()}, counter: counter}
			ctx, tally := usage.Start(context.Background(), "hr", "u", "q", "q")

			toks, err := collect(t, c, ctx, rag.Prompt{User: tc.user})
			if err != nil || len(toks) == 0 {
				t.Fatalf("the answer must stream regardless: toks=%v err=%v", toks, err)
			}
			if counter.calls != tc.wantCalls {
				t.Fatalf("CountTokens calls = %d, want %d", counter.calls, tc.wantCalls)
			}
			if tally.NearLimit() != tc.wantNear {
				t.Fatalf("near limit = %v, want %v", tally.NearLimit(), tc.wantNear)
			}
		})
	}
}
