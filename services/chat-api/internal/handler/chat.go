package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/example/knowledge-assistant/internal/rag"
	"github.com/example/knowledge-assistant/internal/usage"
	"github.com/example/knowledge-assistant/services/chat-api/internal/middleware"
	"github.com/example/knowledge-assistant/services/chat-api/internal/repo"
	"github.com/example/knowledge-assistant/services/chat-api/internal/session"
	"github.com/google/uuid"
)

type ChatHandler struct {
	Orchestrator *rag.Orchestrator
	Sessions     *session.Store
	Repo         *repo.Repo // if nil, chats are not persisted
	Log          *slog.Logger
	// Trace logs the full model response once streaming completes, to close the
	// KA_TRACE pipeline view the orchestrator opens. Verbose; off by default.
	Trace bool
	// Usage, when set (KA_USAGE_TABLE, AWS only), records each query's model
	// token usage. Nil leaves no tally on the context, so every metered client
	// is a passthrough.
	Usage UsageRecorder
}

// UsageRecorder persists one query's usage; usagestore.Store implements it.
type UsageRecorder interface {
	Record(ctx context.Context, t *usage.Tally)
}

type chatReq struct {
	SessionID string `json:"sessionId"` // for uploaded-doc scoping
	ChatID    string `json:"chatId"`    // persistent chat; created on first message if empty
	Message   string `json:"message"`
}

// ServeHTTP streams SSE. Frames:
//
//	event: chat\ndata: {"chatId":"...", "title":"..."}\n\n   (once, if a new chat was created)
//	event: citation\ndata: [...]\n\n
//	event: token\ndata: "..."\n\n
//	event: done\ndata: null\n\n
func (h *ChatHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req chatReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Message == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	scope, ok := middleware.ScopeFromContext(r.Context())
	if !ok {
		http.Error(w, "no team scope", http.StatusForbidden)
		return
	}
	uid := middleware.UserFromContext(r.Context())
	h.Log.Info("chat query", "team", scope.Team().Slug(), "user", uid, "q", req.Message)

	// Ensure a persistent chat exists. Auto-title from first message.
	var chat repo.Chat
	var history []rag.Turn
	if h.Repo != nil {
		if req.ChatID == "" {
			c, err := h.Repo.CreateChat(r.Context(), uid, scope.Team().Slug(), autoTitle(req.Message))
			if err != nil {
				http.Error(w, "create chat: "+err.Error(), http.StatusInternalServerError)
				return
			}
			chat = c
			payload, _ := json.Marshal(map[string]string{"chatId": chat.ID, "title": chat.Title})
			fmt.Fprintf(w, "event: chat\ndata: %s\n\n", payload)
			flusher.Flush()
		} else {
			ok, err := h.Repo.ChatBelongsTo(r.Context(), uid, scope.Team().Slug(), req.ChatID)
			if err != nil {
				http.Error(w, "lookup chat: "+err.Error(), http.StatusInternalServerError)
				return
			}
			if !ok {
				// Matches the cross-team behaviour elsewhere: don't reveal
				// whether the chat exists, just refuse it.
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			chat.ID = req.ChatID
		}
		// Read the conversation before appending this turn, so the question
		// being answered is not also sitting in its own history.
		history = h.history(r.Context(), uid, scope.Team().Slug(), chat.ID)
		if _, err := h.Repo.AppendMessage(r.Context(), chat.ID, "user", req.Message, nil); err != nil {
			h.Log.Warn("persist user message failed", "err", err)
		}
	}

	var sessRetriever rag.Retriever
	if h.Sessions != nil && req.SessionID != "" {
		sessRetriever = h.Sessions.Retriever(uid, req.SessionID, scope.Team().Slug())
	}

	events := make(chan rag.StreamEvent, 32)
	errCh := make(chan error, 1)
	ctx := r.Context()
	var tally *usage.Tally
	if h.Usage != nil {
		ctx, tally = usage.Start(ctx, scope.Team().Slug(), uuid.NewString(), req.Message)
	}
	go func() {
		errCh <- h.Orchestrator.Answer(ctx, req.Message, history, scope, sessRetriever, events)
		close(events)
	}()

	var assistantText strings.Builder
	var citations []rag.Chunk
	for ev := range events {
		payload, _ := json.Marshal(ev.Data)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, payload)
		flusher.Flush()
		switch ev.Type {
		case "token":
			if s, ok := ev.Data.(string); ok {
				assistantText.WriteString(s)
			}
		case "citation":
			if cs, ok := ev.Data.([]rag.Chunk); ok {
				citations = cs
			}
		}
	}
	err := <-errCh
	// Recorded even when the answer failed: tokens spent before the failure
	// are still billed. Detached with `go` so the write never holds the
	// response open; Record ignores the request's cancellation itself.
	if tally != nil && len(tally.Calls()) > 0 {
		go h.Usage.Record(ctx, tally)
	}
	if err != nil {
		h.Log.Error("answer failed", "err", err, "chat", chat.ID)
		fmt.Fprintf(w, "event: error\ndata: %q\n\n", err.Error())
		flusher.Flush()
		return
	}
	if h.Trace {
		h.Log.Info("trace: response", "text", assistantText.String())
	}
	if h.Repo != nil && assistantText.Len() > 0 {
		if _, err := h.Repo.AppendMessage(r.Context(), chat.ID, "assistant", assistantText.String(), citations); err != nil {
			h.Log.Warn("persist assistant message failed", "err", err)
		}
	}
}

func autoTitle(msg string) string {
	msg = strings.TrimSpace(msg)
	if len(msg) > 60 {
		return msg[:57] + "…"
	}
	return msg
}

// maxHistoryTurns bounds how much conversation is replayed to the model. Six
// turns is enough to resolve a follow-up and its referents; beyond that the
// prompt grows on every exchange for context nobody is using.
const maxHistoryTurns = 6

// maxHistoryBytes caps the size of any single replayed message. maxHistoryTurns
// bounds how many messages reach the model, not how large any one is: a user
// who pastes a whole document as one message would otherwise send it verbatim
// on every following turn, an uncapped spike in prompt size, cost and latency.
// The rewrite path already caps its input (internal/rewrite); this is the same
// guard on the answer path. ~4000 bytes keeps a real reply whole while cutting
// a pasted document down to an orienting excerpt.
const maxHistoryBytes = 4000

// history loads the conversation so far, oldest first. A failure here costs
// the follow-up its context, not the answer, so it is logged and dropped --
// the same call to Answer still runs, just without history.
func (h *ChatHandler) history(ctx context.Context, uid, team, chatID string) []rag.Turn {
	if h.Repo == nil || chatID == "" {
		return nil
	}
	msgs, err := h.Repo.ListMessages(ctx, uid, team, chatID)
	if err != nil {
		h.Log.Warn("load chat history failed; answering without it", "err", err, "chat", chatID)
		return nil
	}
	return historyTurns(msgs)
}

// historyTurns applies both budgets -- the turn window and the per-message cap
// -- to loaded messages. Split out from history so it can be tested without a
// database.
func historyTurns(msgs []repo.Message) []rag.Turn {
	if len(msgs) > maxHistoryTurns {
		msgs = msgs[len(msgs)-maxHistoryTurns:]
	}
	out := make([]rag.Turn, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, rag.Turn{Role: m.Role, Content: capBytes(m.Content, maxHistoryBytes)})
	}
	return out
}

// capBytes truncates s to at most n bytes, backing up to a UTF-8 rune boundary
// so the JSON request body stays valid, and marks the cut with an ellipsis.
func capBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}
