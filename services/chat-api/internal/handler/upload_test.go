package handler

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/example/knowledge-assistant/internal/pii"
	"github.com/example/knowledge-assistant/internal/review"
	"github.com/example/knowledge-assistant/internal/team"
	"github.com/example/knowledge-assistant/services/chat-api/internal/middleware"
)

// docxOf wraps text in a minimal .docx, the shape the KB path accepts.
func docxOf(t *testing.T, text string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("word/document.xml")
	_, _ = w.Write([]byte(`<w:document><w:body><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:body></w:document>`))
	_ = zw.Close()
	return buf.String()
}

func multipartTxt(t *testing.T, field, filename, body, persist string) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, _ := w.CreateFormFile(field, filename)
	_, _ = fw.Write([]byte(body))
	_ = w.WriteField("persist", persist)
	_ = w.Close()
	return &buf, w.FormDataContentType()
}

// scopedUpload builds a persist-mode upload request already carrying the team
// scope + user the middleware would install.
func scopedUpload(t *testing.T, filename, body string) *http.Request {
	t.Helper()
	reg := team.NewRegistry(team.DefaultInfos())
	coupa, err := reg.Parse("coupa")
	if err != nil {
		t.Fatal(err)
	}
	buf, ct := multipartTxt(t, "file", filename, body, "true")
	req := httptest.NewRequest(http.MethodPost, "/v1/uploads", buf)
	req.Header.Set("Content-Type", ct)
	return req.WithContext(middleware.ContextWithScopeForTest(req.Context(), coupa, "dev@example.com"))
}

func TestUpload_Persist_CleanEnqueues(t *testing.T) {
	store := review.NewMemoryStore()
	h := &UploadHandler{Review: store, Detector: pii.NewRegexDetector(), Log: slog.Default()}
	rec := httptest.NewRecorder()
	doc := docxOf(t, "Resend the invoice from Coupa.")
	h.ServeHTTP(rec, scopedUpload(t, "runbook.docx", doc))

	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d body = %s", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp["status"] != "pending_review" || resp["reviewId"] == "" {
		t.Fatalf("unexpected response: %v", resp)
	}
	if list, _ := store.List(context.Background(), "coupa"); len(list) != 1 {
		t.Fatalf("expected 1 pending item, got %d", len(list))
	}
	if orig, _ := store.Original(context.Background(), "coupa", resp["reviewId"].(string)); string(orig) != doc {
		t.Fatalf("original not kept: %d bytes, want %d", len(orig), len(doc))
	}
}

func TestUpload_Persist_SensitiveBlocks(t *testing.T) {
	store := review.NewMemoryStore()
	h := &UploadHandler{Review: store, Detector: pii.NewRegexDetector(), Log: slog.Default()}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, scopedUpload(t, "hr.docx", docxOf(t, "Employee SSN 123-45-6789.")))

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("code = %d, want 422; body = %s", rec.Code, rec.Body.String())
	}
	if list, _ := store.List(context.Background(), "coupa"); len(list) != 0 {
		t.Fatalf("sensitive doc must not be enqueued, got %d", len(list))
	}
}

func TestUpload_Mine_FiltersByUploader(t *testing.T) {
	store := review.NewMemoryStore()
	ctx := context.Background()
	t0 := time.Now()
	mine1, _ := store.Enqueue(ctx, review.Item{Team: "coupa", Uploader: "dev@example.com", Filename: "old.pdf", Text: "secret", CreatedAt: t0})
	mine2, _ := store.Enqueue(ctx, review.Item{Team: "coupa", Uploader: "dev@example.com", Filename: "new.pdf", CreatedAt: t0.Add(time.Second)})
	_, _ = store.Enqueue(ctx, review.Item{Team: "coupa", Uploader: "other@example.com", Filename: "theirs.pdf"})
	_ = store.SetStatus(ctx, "coupa", mine1, review.Rejected, "dup")

	reg := team.NewRegistry(team.DefaultInfos())
	coupa, _ := reg.Parse("coupa")
	req := httptest.NewRequest(http.MethodGet, "/v1/uploads/mine", nil)
	req = req.WithContext(middleware.ContextWithScopeForTest(req.Context(), coupa, "dev@example.com"))
	rec := httptest.NewRecorder()
	(&UploadHandler{Review: store, Log: slog.Default()}).Mine(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d", rec.Code)
	}
	var got []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0]["id"] != mine2 || got[1]["id"] != mine1 {
		t.Fatalf("want my two items newest first, got %v", got)
	}
	if got[1]["status"] != "rejected" || got[1]["reason"] != "dup" || got[1]["filename"] != "old.pdf" {
		t.Fatalf("rejected item = %v", got[1])
	}
	if _, leaked := got[0]["uploader"]; leaked {
		t.Fatalf("response carries fields beyond the documented shape: %v", got[0])
	}
}

func scopedUploadWithNote(t *testing.T, note string) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, _ := w.CreateFormFile("file", "runbook.docx")
	_, _ = fw.Write([]byte(docxOf(t, "Resend the invoice from Coupa.")))
	_ = w.WriteField("persist", "true")
	_ = w.WriteField("note", note)
	_ = w.Close()
	reg := team.NewRegistry(team.DefaultInfos())
	coupa, _ := reg.Parse("coupa")
	req := httptest.NewRequest(http.MethodPost, "/v1/uploads", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	return req.WithContext(middleware.ContextWithScopeForTest(req.Context(), coupa, "dev@example.com"))
}

func TestUpload_Persist_CarriesNoteToReviewer(t *testing.T) {
	store := review.NewMemoryStore()
	h := &UploadHandler{Review: store, Detector: pii.NewRegexDetector(), Log: slog.Default()}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, scopedUploadWithNote(t, "  Zebra replay steps  "))
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d body = %s", rec.Code, rec.Body.String())
	}
	list, _ := store.List(context.Background(), "coupa")
	if len(list) != 1 || list[0].Note != "Zebra replay steps" {
		t.Fatalf("note not stored (trimmed): %+v", list)
	}
}

func TestUpload_Persist_NoteTooLong400(t *testing.T) {
	store := review.NewMemoryStore()
	h := &UploadHandler{Review: store, Detector: pii.NewRegexDetector(), Log: slog.Default()}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, scopedUploadWithNote(t, strings.Repeat("x", 501)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400", rec.Code)
	}
	if list, _ := store.List(context.Background(), "coupa"); len(list) != 0 {
		t.Fatalf("over-long note must not enqueue: %+v", list)
	}
}

func TestUpload_Persist_OnlyPDFAndWord(t *testing.T) {
	for _, name := range []string{"notes.md", "notes.txt", "sheet.xlsx"} {
		store := review.NewMemoryStore()
		h := &UploadHandler{Review: store, Detector: pii.NewRegexDetector(), Log: slog.Default()}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, scopedUpload(t, name, "Resend the invoice from Coupa."))
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("%s: code = %d, want 415", name, rec.Code)
		}
		if list, _ := store.List(context.Background(), "coupa"); len(list) != 0 {
			t.Fatalf("%s: must not be queued", name)
		}
	}
}
