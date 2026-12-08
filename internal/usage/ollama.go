package usage

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

// OllamaTransport meters calls to a local Ollama. Every Ollama client here
// (rerank, rewrite, classify, query embeds) takes an *http.Client, and every
// non-streaming Ollama reply carries its token counts, so one RoundTripper
// covers them all without touching the clients.
//
// Local models cost nothing, so calls are recorded at $0 with no price lookup
// and no "unpriced model" warning. With no tally on the request it is a
// passthrough.
type OllamaTransport struct {
	Next   http.RoundTripper // nil -> http.DefaultTransport
	Caller string
}

func (o OllamaTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	next := o.Next
	if next == nil {
		next = http.DefaultTransport
	}
	start := time.Now()
	resp, err := next.RoundTrip(req)
	if err != nil || From(req.Context()) == nil || resp.StatusCode >= 300 {
		return resp, err
	}
	// The client still has to read the body, so buffer it and hand back a
	// copy. Replies are one JSON object (stream is off): a chat answer or one
	// embedding vector.
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))

	var counts struct {
		Model           string `json:"model"`
		PromptEvalCount int    `json:"prompt_eval_count"`
		EvalCount       int    `json:"eval_count"`
	}
	if json.Unmarshal(body, &counts) == nil {
		Add(req.Context(), Call{
			Caller: o.Caller, Model: counts.Model,
			InputTokens: counts.PromptEvalCount, OutputTokens: counts.EvalCount,
			DurationMs: time.Since(start).Milliseconds(),
		})
	}
	return resp, nil
}
