package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/example/knowledge-assistant/internal/index"
	"github.com/example/knowledge-assistant/internal/ingest"
	"github.com/example/knowledge-assistant/internal/rag"
	"github.com/example/knowledge-assistant/internal/review"
	"github.com/example/knowledge-assistant/services/chat-api/internal/middleware"
	"github.com/go-chi/chi/v5"
)

// AdminHandler serves the human review queue: list pending uploads for the
// caller's team, and approve (index) or reject them. Approval is the only path
// that promotes an uploaded document into the shared index.
type AdminHandler struct {
	Review   review.Store
	Indexer  *index.Indexer // nil in fixtures mode; Approve then returns 503
	Embedder rag.Embedder
	// Publish writes an approved upload to durable storage so the reseed keeps
	// it. Nil with the in-memory queue: approval then lasts until the next reseed.
	Publish func(ctx context.Context, it review.Item) error
	// Unpublish undoes Publish when the approval then fails to record (a
	// write error, or another admin rejecting at the same moment).
	Unpublish func(ctx context.Context, it review.Item) error
	Log       *slog.Logger
}

const maxReasonLen = 500

func (h *AdminHandler) List(w http.ResponseWriter, r *http.Request) {
	scope, ok := middleware.ScopeFromContext(r.Context())
	if !ok {
		http.Error(w, "no team scope", http.StatusForbidden)
		return
	}
	items, err := h.Review.List(r.Context(), scope.Team().Slug())
	if err != nil {
		http.Error(w, "list failed", http.StatusInternalServerError)
		return
	}
	pending := []review.Item{}
	for _, it := range items {
		if it.Status == review.Pending {
			pending = append(pending, it)
		}
	}
	items = pending
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(items)
}

func (h *AdminHandler) Reject(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	team, ok := teamOf(w, r)
	if !ok {
		return
	}
	// The reason is optional: an empty body rejects without one.
	var body struct {
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, "body must be JSON like {\"reason\": \"...\"}", http.StatusBadRequest)
		return
	}
	if len([]rune(body.Reason)) > maxReasonLen {
		http.Error(w, "reason must be at most 500 characters", http.StatusBadRequest)
		return
	}
	if err := h.Review.SetStatus(r.Context(), team, id, review.Rejected, body.Reason); err != nil {
		h.status404or500(w, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// Text serves the document as it would be indexed, so the reviewer judges
// exactly what users will be answered from.
func (h *AdminHandler) Text(w http.ResponseWriter, r *http.Request) {
	team, ok := teamOf(w, r)
	if !ok {
		return
	}
	it, err := h.Review.Get(r.Context(), team, chi.URLParam(r, "id"))
	if err != nil {
		h.status404or500(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, review.Body(it))
}

// Original serves the file as uploaded. kbFormat admits only PDF and .docx,
// but the bytes are still the uploader's: nosniff and a sandbox CSP keep a
// crafted file from running as this origin; .docx downloads.
func (h *AdminHandler) Original(w http.ResponseWriter, r *http.Request) {
	team, ok := teamOf(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	it, err := h.Review.Get(r.Context(), team, id)
	if err != nil {
		h.status404or500(w, err)
		return
	}
	b, err := h.Review.Original(r.Context(), team, id)
	if err != nil {
		h.status404or500(w, err)
		return
	}
	disp, ctype := "attachment", "application/octet-stream"
	switch strings.ToLower(filepath.Ext(it.Filename)) {
	case ".pdf":
		disp, ctype = "inline", "application/pdf"
	case ".docx":
		ctype = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": it.Filename}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	_, _ = w.Write(b)
}

// Approve indexes the document, publishes it for the reseed, then marks it
// approved. Status advances only after both succeed, so a failure leaves the
// item pending and a retry re-indexes the same chunk ids. Index comes before
// publish: if publishing fails and the item is later rejected, the stray
// chunks vanish at the next reseed, whereas a stray S3 object would be
// re-indexed forever.
func (h *AdminHandler) Approve(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	team, ok := teamOf(w, r)
	if !ok {
		return
	}
	it, err := h.Review.Get(r.Context(), team, id)
	if err != nil {
		h.status404or500(w, err)
		return
	}
	if it.Status != review.Pending {
		h.status404or500(w, review.ErrNotPending)
		return
	}
	if h.Indexer == nil {
		http.Error(w, "indexing unavailable (fixtures mode); run with OpenSearch configured", http.StatusServiceUnavailable)
		return
	}
	// PageID and body match what the reseed derives from the published
	// object, so the same chunks get the same ids either way.
	page := ingest.Page{
		Team:      it.Team,
		SpaceKey:  "UPLOAD",
		PageID:    review.UploadPageID(it.ID),
		Title:     it.Filename,
		URL:       "upload://" + it.ID + "/" + it.Filename,
		Markdown:  review.Body(it),
		UpdatedAt: time.Now(),
	}
	n, err := ingest.Ingest(r.Context(), page, h.Embedder, h.Indexer)
	if err != nil {
		http.Error(w, "index failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	if n == 0 {
		// Reporting success here would tell the admin the doc is live when no
		// question can find it; not publishing keeps the reseed from carrying it.
		http.Error(w, "no indexable text in this document; reject it and ask for a re-upload", http.StatusUnprocessableEntity)
		return
	}
	if h.Publish != nil {
		if err := h.Publish(r.Context(), it); err != nil {
			h.Log.Error("review publish failed", "id", it.ID, "err", err)
			http.Error(w, "publish failed; the item is still pending, retry approve", http.StatusBadGateway)
			return
		}
	}
	if err := h.Review.SetStatus(r.Context(), team, id, review.Approved, ""); err != nil {
		// The document is published but not approved. Left there, a later
		// reject would still be re-indexed by every reseed, so take it back;
		// the stray chunks in the live index go at the next reseed.
		if h.Publish != nil && h.Unpublish != nil {
			if uerr := h.Unpublish(r.Context(), it); uerr != nil {
				h.Log.Error("review unpublish failed; delete the object by hand", "key", review.UploadKey(it), "err", uerr)
			}
		}
		h.status404or500(w, err)
		return
	}
	h.Log.Info("review approved", "id", it.ID, "team", it.Team, "file", it.Filename, "published", h.Publish != nil)
	w.WriteHeader(http.StatusOK)
}

func (h *AdminHandler) status404or500(w http.ResponseWriter, err error) {
	if errors.Is(err, review.ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if errors.Is(err, review.ErrNotPending) {
		http.Error(w, "already approved or rejected", http.StatusConflict)
		return
	}
	http.Error(w, "internal error", http.StatusInternalServerError)
}

func teamOf(w http.ResponseWriter, r *http.Request) (string, bool) {
	scope, ok := middleware.ScopeFromContext(r.Context())
	if !ok {
		http.Error(w, "no team scope", http.StatusForbidden)
		return "", false
	}
	return scope.Team().Slug(), true
}
