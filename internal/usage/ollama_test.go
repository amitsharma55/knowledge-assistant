package usage

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// ollamaServer answers every request with body and status.
func ollamaServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func post(t *testing.T, ctx context.Context, caller, url string) (int, string) {
	t.Helper()
	c := &http.Client{Transport: OllamaTransport{Caller: caller}}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, url, nil)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

const chatReply = `{"model":"gpt-oss:20b","message":{"role":"assistant","content":"{\"order\":[1,0]}"},"prompt_eval_count":120,"eval_count":30}`

func TestOllamaTransportRecordsChatTokensAndLeavesTheBodyIntact(t *testing.T) {
	ctx, tally := Start(context.Background(), "star", "q1", "why?")
	_, body := post(t, ctx, "rerank", ollamaServer(t, 200, chatReply).URL+"/api/chat")

	var out struct {
		Message struct{ Content string } `json:"message"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil || out.Message.Content != `{"order":[1,0]}` {
		t.Fatalf("caller got body %q (err %v); metering must not consume it", body, err)
	}
	calls := tally.Calls()
	if len(calls) != 1 {
		t.Fatalf("calls = %+v, want one", calls)
	}
	want := Call{Caller: "rerank", Model: "gpt-oss:20b", InputTokens: 120, OutputTokens: 30}
	if calls[0] != want {
		t.Fatalf("call = %+v, want %+v (local models cost 0)", calls[0], want)
	}
}

func TestOllamaTransportRecordsEmbedInputTokens(t *testing.T) {
	ctx, tally := Start(context.Background(), "star", "q1", "why?")
	post(t, ctx, "embed", ollamaServer(t, 200, `{"model":"nomic-embed-text","embeddings":[[0.1,0.2]],"prompt_eval_count":9}`).URL+"/api/embed")
	calls := tally.Calls()
	if len(calls) != 1 || calls[0].Caller != "embed" || calls[0].Model != "nomic-embed-text" || calls[0].InputTokens != 9 || calls[0].OutputTokens != 0 {
		t.Fatalf("calls = %+v, want one embed call with 9 input tokens", calls)
	}
}

func TestOllamaTransportIsAPassthroughWithoutATally(t *testing.T) {
	code, body := post(t, context.Background(), "rerank", ollamaServer(t, 200, chatReply).URL+"/api/chat")
	if code != 200 || body != chatReply {
		t.Fatalf("got %d %q, want the reply untouched", code, body)
	}
}

func TestOllamaTransportSkipsFailedCalls(t *testing.T) {
	ctx, tally := Start(context.Background(), "star", "q1", "why?")
	code, body := post(t, ctx, "rerank", ollamaServer(t, 404, `{"error":"model \"gpt-oss:20b\" not found"}`).URL+"/api/chat")
	if code != 404 || body != `{"error":"model \"gpt-oss:20b\" not found"}` {
		t.Fatalf("got %d %q, want the error passed through for the client's message", code, body)
	}
	if n := len(tally.Calls()); n != 0 {
		t.Fatalf("recorded %d calls for a failed request, want 0", n)
	}
}
