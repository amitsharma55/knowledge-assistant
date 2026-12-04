package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/example/knowledge-assistant/internal/rag"
	"github.com/example/knowledge-assistant/internal/team"
	"github.com/example/knowledge-assistant/internal/usage"
	"github.com/example/knowledge-assistant/services/chat-api/internal/middleware"
)

// stubLLM stands in for a metered model client: it adds a usage call to
// whatever tally the context carries, then streams one token.
type stubLLM struct {
	sawTally bool
	call     *usage.Call // nil -> record nothing
	err      error
}

func (s *stubLLM) Stream(ctx context.Context, _ rag.Prompt, out chan<- rag.StreamEvent) error {
	s.sawTally = usage.From(ctx) != nil
	if s.call != nil {
		usage.Add(ctx, *s.call)
	}
	if s.err != nil {
		return s.err
	}
	out <- rag.StreamEvent{Type: "token", Data: "Hello!"}
	return nil
}

type stubRecorder struct{ got chan *usage.Tally }

func (s *stubRecorder) Record(_ context.Context, t *usage.Tally) { s.got <- t }

func (s *stubRecorder) wait(t *testing.T) *usage.Tally {
	t.Helper()
	select {
	case got := <-s.got:
		return got
	case <-time.After(2 * time.Second):
		t.Fatal("usage was never recorded")
		return nil
	}
}

func (s *stubRecorder) none(t *testing.T) {
	t.Helper()
	select {
	case got := <-s.got:
		t.Fatalf("unexpected usage record: %+v", got)
	case <-time.After(100 * time.Millisecond):
	}
}

// chat sends one message as a star user. "hi" takes the greeting path: one
// LLM call, no retrieval, so the stub LLM is the only collaborator needed.
func chat(t *testing.T, h *ChatHandler, msg string) *httptest.ResponseRecorder {
	t.Helper()
	star, _ := team.NewRegistry(team.DefaultInfos()).Parse("star")
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/messages", strings.NewReader(`{"message":"`+msg+`"}`))
	r = r.WithContext(middleware.ContextWithScopeForTest(r.Context(), star, "dev@example.com"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func TestChatRecordsUsagePerQuery(t *testing.T) {
	llm := &stubLLM{call: &usage.Call{Caller: "answer", Model: "m", InputTokens: 50, OutputTokens: 5}}
	rec := &stubRecorder{got: make(chan *usage.Tally, 1)}
	h := &ChatHandler{Orchestrator: &rag.Orchestrator{LLM: llm}, Usage: rec, Log: slog.Default()}

	if body := chat(t, h, "hi").Body.String(); !strings.Contains(body, "Hello!") {
		t.Fatalf("answer did not stream: %s", body)
	}
	got := rec.wait(t)
	if got.Team != "star" || got.Question != "hi" || got.QueryID == "" {
		t.Fatalf("tally identity = team %q question %q id %q", got.Team, got.Question, got.QueryID)
	}
	if in, out, _ := got.Totals(); in != 50 || out != 5 {
		t.Fatalf("totals = %d/%d, want 50/5", in, out)
	}
}

func TestChatQueryIDsAreUnique(t *testing.T) {
	rec := &stubRecorder{got: make(chan *usage.Tally, 2)}
	h := &ChatHandler{Orchestrator: &rag.Orchestrator{LLM: &stubLLM{call: &usage.Call{Caller: "answer"}}}, Usage: rec, Log: slog.Default()}
	chat(t, h, "hi")
	chat(t, h, "hi")
	if a, b := rec.wait(t).QueryID, rec.wait(t).QueryID; a == b {
		t.Fatalf("two queries share id %q; the sort key would collide", a)
	}
}

func TestChatRecordsUsageWhenTheAnswerFails(t *testing.T) {
	// Tokens spent before a failure are still billed, so they still count.
	llm := &stubLLM{call: &usage.Call{Caller: "answer", InputTokens: 50}, err: errors.New("stream broke")}
	rec := &stubRecorder{got: make(chan *usage.Tally, 1)}
	h := &ChatHandler{Orchestrator: &rag.Orchestrator{LLM: llm}, Usage: rec, Log: slog.Default()}

	chat(t, h, "hi")
	if in, _, _ := rec.wait(t).Totals(); in != 50 {
		t.Fatalf("input tokens = %d, want 50", in)
	}
}

func TestChatSkipsRecordWithNoModelCalls(t *testing.T) {
	// The mock LLM and other unmetered paths add nothing; an all-zero row would
	// only pad the dashboard.
	rec := &stubRecorder{got: make(chan *usage.Tally, 1)}
	h := &ChatHandler{Orchestrator: &rag.Orchestrator{LLM: &stubLLM{}}, Usage: rec, Log: slog.Default()}
	chat(t, h, "hi")
	rec.none(t)
}

func TestChatWithoutUsageStartsNoTally(t *testing.T) {
	// Metering off (local dev): no tally on the context, so every metered
	// client stays a passthrough.
	llm := &stubLLM{call: &usage.Call{Caller: "answer"}}
	h := &ChatHandler{Orchestrator: &rag.Orchestrator{LLM: llm}, Log: slog.Default()}
	chat(t, h, "hi")
	if llm.sawTally {
		t.Fatal("a tally was started with metering off")
	}
}
