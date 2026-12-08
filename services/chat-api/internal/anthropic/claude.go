// Package anthropic is a minimal streaming client for the Anthropic Messages
// API. It implements rag.LLM. Kept dependency-free so the prototype does not
// require an external SDK; swap in github.com/anthropics/anthropic-sdk-go
// later if we need advanced features (tools, vision, prompt caching).
package anthropic

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/example/knowledge-assistant/internal/rag"
	"github.com/example/knowledge-assistant/internal/usage"
)

const endpoint = "https://api.anthropic.com/v1/messages"

type Client struct {
	APIKey    string
	Model     string
	MaxTokens int
	HTTP      *http.Client
	// Prices costs the answer's tokens for the query's usage tally; Log
	// carries the one "unpriced model" warning. Both matter only when a
	// tally is running (KA_USAGE_TABLE set).
	Prices usage.Prices
	Log    *slog.Logger
}

type messagesReq struct {
	Model     string    `json:"model"`
	MaxTokens int       `json:"max_tokens"`
	Stream    bool      `json:"stream"`
	System    string    `json:"system,omitempty"`
	Messages  []message `json:"messages"`
}

// message is rag.Turn: same role/content JSON shape the Messages API takes.
type message = rag.Turn

// Messages renders the prompt as the Messages API's alternating turns: the
// conversation so far, then this turn's context and question.
//
// The API requires the sequence to start with a user turn and alternate, so a
// history that begins with an assistant message -- or repeats a role, which a
// failed turn can leave behind in storage -- is dropped rather than sent. A
// rejected request would cost the answer entirely; losing a turn of context
// only costs some of it. Bedrock's Converse API has the same rule, so the
// Bedrock Claude client reuses this.
func Messages(p rag.Prompt) []rag.Turn {
	out := make([]message, 0, len(p.History)+1)
	want := "user"
	for _, t := range p.History {
		if t.Role != want || strings.TrimSpace(t.Content) == "" {
			continue
		}
		out = append(out, t)
		if want == "user" {
			want = "assistant"
		} else {
			want = "user"
		}
	}
	// This turn is a user turn, so anything ending on one must go.
	if n := len(out); n > 0 && out[n-1].Role == "user" {
		out = out[:n-1]
	}
	return append(out, message{Role: "user", Content: p.User})
}

// Stream sends the prompt's instructions in the request's top-level `system`
// field and its context and question as the user turn, then forwards Claude's
// content_block_delta text events to `out` as rag.StreamEvent{Type:"token"}.
func (c *Client) Stream(ctx context.Context, prompt rag.Prompt, out chan<- rag.StreamEvent) error {
	maxTok := c.MaxTokens
	if maxTok == 0 {
		maxTok = 1024
	}
	msgs := Messages(prompt)
	body, _ := json.Marshal(messagesReq{
		Model: c.Model, MaxTokens: maxTok, Stream: true,
		System:   prompt.System,
		Messages: msgs,
	})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	req.Header.Set("x-api-key", c.APIKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("content-type", "application/json")
	req.Header.Set("accept", "text/event-stream")

	start := time.Now()
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("anthropic request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("anthropic %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}

	// Usage arrives in the stream: input tokens on message_start, the running
	// output total on message_delta. Recorded on any return once
	// message_start was seen, so a stopped or failed answer still counts the
	// tokens it was billed for.
	var in, outTok int
	if usage.From(ctx) != nil {
		defer func() {
			if in == 0 {
				return
			}
			var text strings.Builder
			text.WriteString(prompt.System)
			for _, m := range msgs {
				text.WriteString(m.Content)
			}
			usage.Add(ctx, usage.Call{
				Caller: "answer", Model: c.Model,
				EstimatedInput: usage.Estimate(c.Model, text.String()),
				InputTokens:    in, OutputTokens: outTok,
				CostUSD:    c.Prices.CostOrWarn(c.Log, c.Model, in, outTok),
				DurationMs: time.Since(start).Milliseconds(),
			})
		}()
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var evt struct {
			Type  string `json:"type"`
			Delta struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"delta"`
			Message struct {
				Usage struct {
					InputTokens int `json:"input_tokens"`
				} `json:"usage"`
			} `json:"message"`
			Usage struct {
				OutputTokens int `json:"output_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(data), &evt); err != nil {
			continue
		}
		switch evt.Type {
		case "message_start":
			in = evt.Message.Usage.InputTokens
		case "message_delta":
			outTok = evt.Usage.OutputTokens
		}
		if evt.Type != "content_block_delta" || evt.Delta.Type != "text_delta" || evt.Delta.Text == "" {
			continue
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case out <- rag.StreamEvent{Type: "token", Data: evt.Delta.Text}:
		}
	}
	return scanner.Err()
}
