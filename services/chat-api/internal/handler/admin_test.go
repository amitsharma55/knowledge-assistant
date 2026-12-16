package handler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/example/knowledge-assistant/internal/index"
	"github.com/example/knowledge-assistant/internal/review"
	"github.com/example/knowledge-assistant/internal/team"
	"github.com/example/knowledge-assistant/services/chat-api/internal/middleware"
	"github.com/go-chi/chi/v5"
)

// adminReq builds a scoped request carrying chi URL param id=<id>.
func adminReq(t *testing.T, method, id string) *http.Request {
	t.Helper()
	return adminReqBody(t, method, id, "")
}

func adminReqBody(t *testing.T, method, id, body string) *http.Request {
	t.Helper()
	reg := team.NewRegistry(team.DefaultInfos())
	coupa, _ := reg.Parse("coupa")
	r := httptest.NewRequest(method, "/v1/admin/pending", strings.NewReader(body))
	ctx := middleware.ContextWithScopeForTest(r.Context(), coupa, "dev@example.com")
	if id != "" {
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("id", id)
		ctx = context.WithValue(ctx, chi.RouteCtxKey, rctx)
	}
	return r.WithContext(ctx)
}

func TestAdmin_List(t *testing.T) {
	store := review.NewMemoryStore()
	_, _ = store.Enqueue(context.Background(), review.Item{Team: "coupa", Filename: "a.pdf", Text: "hi"})
	_, _ = store.Enqueue(context.Background(), review.Item{Team: "star", Filename: "secret.pdf", Text: "hi"})
	h := &AdminHandler{Review: store, Log: slog.Default()}

	rec := httptest.NewRecorder()
	h.List(rec, adminReq(t, http.MethodGet, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("list code = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "a.pdf") {
		t.Fatalf("list missing coupa item: %s", body)
	}
	if strings.Contains(body, "secret.pdf") {
		t.Fatalf("list leaked another team's item: %s", body)
	}
}

func TestAdmin_Reject(t *testing.T) {
	store := review.NewMemoryStore()
	id, _ := store.Enqueue(context.Background(), review.Item{Team: "coupa", Filename: "a.pdf"})
	h := &AdminHandler{Review: store, Log: slog.Default()}

	rec := httptest.NewRecorder()
	h.Reject(rec, adminReq(t, http.MethodPost, id))
	if rec.Code != http.StatusOK {
		t.Fatalf("reject code = %d", rec.Code)
	}
	got, _ := store.Get(context.Background(), "coupa", id)
	if got.Status != review.Rejected {
		t.Fatalf("status = %q, want rejected", got.Status)
	}
}

func TestAdmin_Reject_NotFound(t *testing.T) {
	h := &AdminHandler{Review: review.NewMemoryStore(), Log: slog.Default()}
	rec := httptest.NewRecorder()
	h.Reject(rec, adminReq(t, http.MethodPost, "nope"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("code = %d, want 404", rec.Code)
	}
}

func TestAdmin_Approve_NoIndexer(t *testing.T) {
	store := review.NewMemoryStore()
	id, _ := store.Enqueue(context.Background(), review.Item{Team: "coupa", Filename: "a.pdf", Text: "hi"})
	h := &AdminHandler{Review: store, Log: slog.Default()} // Indexer nil = fixtures mode

	rec := httptest.NewRecorder()
	h.Approve(rec, adminReq(t, http.MethodPost, id))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("code = %d, want 503", rec.Code)
	}
	// item must stay pending so it can be approved once indexing is available
	got, _ := store.Get(context.Background(), "coupa", id)
	if got.Status != review.Pending {
		t.Fatalf("status = %q, want still pending", got.Status)
	}
}

type stubEmbedder struct{}

func (stubEmbedder) Embed(context.Context, string) ([]float32, error) {
	return []float32{0.1, 0.2}, nil
}

// bulkServer is an OpenSearch stand-in that records each _bulk body and the
// order of events, so a test can assert indexing happened before publishing.
func bulkServer(t *testing.T, events *[]string) *index.Indexer {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		*events = append(*events, "bulk:"+string(b))
		_, _ = w.Write([]byte(`{"errors":false,"items":[]}`))
	}))
	t.Cleanup(srv.Close)
	return &index.Indexer{BaseURL: srv.URL, Index: "kb", HTTP: srv.Client()}
}

func TestAdmin_Approve_PublishesAfterIndex(t *testing.T) {
	store := review.NewMemoryStore()
	id, _ := store.Enqueue(context.Background(), review.Item{Team: "coupa", Filename: "a.pdf", Text: "Resend the invoice."})
	var events []string
	h := &AdminHandler{
		Review: store, Indexer: bulkServer(t, &events), Embedder: stubEmbedder{}, Log: slog.Default(),
		Publish: func(_ context.Context, it review.Item) error {
			events = append(events, "publish:"+it.ID)
			return nil
		},
	}
	rec := httptest.NewRecorder()
	h.Approve(rec, adminReq(t, http.MethodPost, id))
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d body = %s", rec.Code, rec.Body.String())
	}
	if len(events) != 2 || !strings.HasPrefix(events[0], "bulk:") || events[1] != "publish:"+id {
		t.Fatalf("want index then publish, got %q", events)
	}
	if !strings.Contains(events[0], `"pageId":"`+review.UploadPageID(id)+`"`) {
		t.Fatalf("indexed under the wrong page id (reseed would duplicate): %s", events[0])
	}
	if got, _ := store.Get(context.Background(), "coupa", id); got.Status != review.Approved {
		t.Fatalf("status = %q, want approved", got.Status)
	}
}

// An approve that indexes nothing must not report success: the admin would
// think the doc is live while no question can ever find it.
func TestAdmin_Approve_NoChunks422StaysPending(t *testing.T) {
	store := review.NewMemoryStore()
	id, _ := store.Enqueue(context.Background(), review.Item{Team: "coupa", Filename: "a.pdf", Text: ""})
	var events []string
	h := &AdminHandler{
		Review: store, Indexer: bulkServer(t, &events), Embedder: stubEmbedder{}, Log: slog.Default(),
		Publish: func(_ context.Context, it review.Item) error {
			events = append(events, "publish:"+it.ID)
			return nil
		},
	}
	rec := httptest.NewRecorder()
	h.Approve(rec, adminReq(t, http.MethodPost, id))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("code = %d, want 422", rec.Code)
	}
	for _, e := range events {
		if strings.HasPrefix(e, "publish:") {
			t.Fatalf("published a doc with no chunks; the reseed would carry it forever")
		}
	}
	if got, _ := store.Get(context.Background(), "coupa", id); got.Status != review.Pending {
		t.Fatalf("status = %q, want still pending", got.Status)
	}
}

func TestAdmin_Approve_PublishFails502StaysPending(t *testing.T) {
	store := review.NewMemoryStore()
	id, _ := store.Enqueue(context.Background(), review.Item{Team: "coupa", Filename: "a.pdf", Text: "x"})
	var events []string
	h := &AdminHandler{
		Review: store, Indexer: bulkServer(t, &events), Embedder: stubEmbedder{}, Log: slog.Default(),
		Publish: func(context.Context, review.Item) error { return errors.New("s3 down") },
	}
	rec := httptest.NewRecorder()
	h.Approve(rec, adminReq(t, http.MethodPost, id))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("code = %d, want 502", rec.Code)
	}
	if got, _ := store.Get(context.Background(), "coupa", id); got.Status != review.Pending {
		t.Fatalf("status = %q, want still pending", got.Status)
	}
}

func TestAdmin_Approve_OtherTeam404(t *testing.T) {
	store := review.NewMemoryStore()
	id, _ := store.Enqueue(context.Background(), review.Item{Team: "star", Filename: "a.pdf", Text: "x"})
	var events []string
	published := false
	h := &AdminHandler{
		Review: store, Indexer: bulkServer(t, &events), Embedder: stubEmbedder{}, Log: slog.Default(),
		Publish: func(context.Context, review.Item) error { published = true; return nil },
	}
	rec := httptest.NewRecorder()
	h.Approve(rec, adminReq(t, http.MethodPost, id)) // caller is coupa
	if rec.Code != http.StatusNotFound {
		t.Fatalf("code = %d, want 404", rec.Code)
	}
	if published || len(events) != 0 {
		t.Fatalf("another team's item was indexed or published: %q", events)
	}
}

func TestAdmin_Approve_NotPending409(t *testing.T) {
	store := review.NewMemoryStore()
	id, _ := store.Enqueue(context.Background(), review.Item{Team: "coupa", Filename: "a.pdf", Text: "x"})
	_ = store.SetStatus(context.Background(), "coupa", id, review.Rejected, "")
	var events []string
	h := &AdminHandler{Review: store, Indexer: bulkServer(t, &events), Embedder: stubEmbedder{}, Log: slog.Default()}
	rec := httptest.NewRecorder()
	h.Approve(rec, adminReq(t, http.MethodPost, id))
	if rec.Code != http.StatusConflict {
		t.Fatalf("code = %d, want 409", rec.Code)
	}
	if len(events) != 0 {
		t.Fatalf("decided item was re-indexed")
	}
}

func TestAdmin_Reject_StoresReason(t *testing.T) {
	store := review.NewMemoryStore()
	id, _ := store.Enqueue(context.Background(), review.Item{Team: "coupa", Filename: "a.pdf"})
	h := &AdminHandler{Review: store, Log: slog.Default()}
	rec := httptest.NewRecorder()
	h.Reject(rec, adminReqBody(t, http.MethodPost, id, `{"reason":"duplicate of X"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d", rec.Code)
	}
	if got, _ := store.Get(context.Background(), "coupa", id); got.Reason != "duplicate of X" {
		t.Fatalf("reason = %q", got.Reason)
	}
}

func TestAdmin_Reject_ReasonTooLong400(t *testing.T) {
	store := review.NewMemoryStore()
	id, _ := store.Enqueue(context.Background(), review.Item{Team: "coupa", Filename: "a.pdf"})
	h := &AdminHandler{Review: store, Log: slog.Default()}
	rec := httptest.NewRecorder()
	h.Reject(rec, adminReqBody(t, http.MethodPost, id, `{"reason":"`+strings.Repeat("x", 501)+`"}`))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400", rec.Code)
	}
	if got, _ := store.Get(context.Background(), "coupa", id); got.Status != review.Pending {
		t.Fatalf("status = %q, want still pending", got.Status)
	}
}

func TestAdmin_Reject_NotPending409(t *testing.T) {
	store := review.NewMemoryStore()
	id, _ := store.Enqueue(context.Background(), review.Item{Team: "coupa", Filename: "a.pdf"})
	_ = store.SetStatus(context.Background(), "coupa", id, review.Approved, "")
	h := &AdminHandler{Review: store, Log: slog.Default()}
	rec := httptest.NewRecorder()
	h.Reject(rec, adminReq(t, http.MethodPost, id))
	if rec.Code != http.StatusConflict {
		t.Fatalf("code = %d, want 409", rec.Code)
	}
}

func TestAdmin_Text_ReturnsBody(t *testing.T) {
	store := review.NewMemoryStore()
	it := review.Item{Team: "coupa", Filename: "a.pdf", Text: "Resend the invoice."}
	id, _ := store.Enqueue(context.Background(), it)
	it.ID = id
	h := &AdminHandler{Review: store, Log: slog.Default()}
	rec := httptest.NewRecorder()
	h.Text(rec, adminReq(t, http.MethodGet, id))
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("code = %d ct = %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec.Body.String() != review.Body(it) {
		t.Fatalf("body = %q, want %q", rec.Body.String(), review.Body(it))
	}
}

func TestAdmin_Text_OtherTeam404(t *testing.T) {
	store := review.NewMemoryStore()
	id, _ := store.Enqueue(context.Background(), review.Item{Team: "star", Filename: "a.pdf", Text: "x"})
	h := &AdminHandler{Review: store, Log: slog.Default()}
	rec := httptest.NewRecorder()
	h.Text(rec, adminReq(t, http.MethodGet, id))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("code = %d, want 404", rec.Code)
	}
}

// failingStatusStore lets Get succeed but fails the final SetStatus, as a
// transient S3 write error or a concurrent reject would.
type failingStatusStore struct {
	review.Store
	err error
}

func (s failingStatusStore) SetStatus(context.Context, string, string, review.Status, string) error {
	return s.err
}

func TestAdmin_Approve_UnpublishesWhenStatusFails(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		code int
	}{
		"transient write error": {errors.New("s3 put failed"), http.StatusInternalServerError},
		"rejected concurrently": {review.ErrNotPending, http.StatusConflict},
	} {
		t.Run(name, func(t *testing.T) {
			mem := review.NewMemoryStore()
			id, _ := mem.Enqueue(context.Background(), review.Item{Team: "coupa", Filename: "a.pdf", Text: "x"})
			var events []string
			h := &AdminHandler{
				Review: failingStatusStore{mem, tc.err}, Indexer: bulkServer(t, &events), Embedder: stubEmbedder{}, Log: slog.Default(),
				Publish:   func(_ context.Context, it review.Item) error { events = append(events, "publish:"+it.ID); return nil },
				Unpublish: func(_ context.Context, it review.Item) error { events = append(events, "unpublish:"+it.ID); return nil },
			}
			rec := httptest.NewRecorder()
			h.Approve(rec, adminReq(t, http.MethodPost, id))
			if rec.Code != tc.code {
				t.Fatalf("code = %d, want %d", rec.Code, tc.code)
			}
			if len(events) != 3 || events[2] != "unpublish:"+id {
				t.Fatalf("published object must be removed when the approval did not stick; events %q", events)
			}
		})
	}
}

func TestAdmin_Original_ServesPDFInlineSandboxed(t *testing.T) {
	store := review.NewMemoryStore()
	id, _ := store.Enqueue(context.Background(), review.Item{Team: "coupa", Filename: "a.pdf", Text: "x", Original: []byte("%PDF")})
	h := &AdminHandler{Review: store, Log: slog.Default()}
	rec := httptest.NewRecorder()
	h.Original(rec, adminReq(t, http.MethodGet, id))
	if rec.Code != http.StatusOK || rec.Body.String() != "%PDF" {
		t.Fatalf("code = %d body = %q", rec.Code, rec.Body.String())
	}
	for k, want := range map[string]string{
		"Content-Type":            "application/pdf",
		"Content-Disposition":     `inline; filename=a.pdf`,
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "sandbox",
	} {
		if got := rec.Header().Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}

func TestAdmin_Original_DocxDownloadsAndOtherTeam404(t *testing.T) {
	store := review.NewMemoryStore()
	mine, _ := store.Enqueue(context.Background(), review.Item{Team: "coupa", Filename: "a.docx", Text: "x", Original: []byte("PK")})
	theirs, _ := store.Enqueue(context.Background(), review.Item{Team: "star", Filename: "b.pdf", Text: "x", Original: []byte("%PDF")})
	h := &AdminHandler{Review: store, Log: slog.Default()}

	rec := httptest.NewRecorder()
	h.Original(rec, adminReq(t, http.MethodGet, mine))
	if d := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(d, "attachment") {
		t.Fatalf("docx disposition = %q, want attachment", d)
	}
	rec = httptest.NewRecorder()
	h.Original(rec, adminReq(t, http.MethodGet, theirs))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("other team code = %d, want 404", rec.Code)
	}
}
