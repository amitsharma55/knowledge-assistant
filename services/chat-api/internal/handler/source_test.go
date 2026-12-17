package handler

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/example/knowledge-assistant/internal/review"
	"github.com/example/knowledge-assistant/internal/team"
	"github.com/example/knowledge-assistant/services/chat-api/internal/middleware"
)

type stubS3Getter struct{ objects map[string]string }

func (s stubS3Getter) GetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	b, ok := s.objects[*in.Bucket+"/"+*in.Key]
	if !ok {
		return nil, &types.NoSuchKey{}
	}
	return &s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader(b))}, nil
}

func TestSource(t *testing.T) {
	h := &SourceHandler{Bucket: "docs", Log: slog.New(slog.DiscardHandler), S3: stubS3Getter{objects: map[string]string{
		"docs/coupa/avr.md":        "# AVR",
		"docs/coupa/spec.pdf":      "%PDF",
		"docs/hr/payroll.md":       "# Payroll",
		"docs/review/coupa/x.json": "{}",
	}}}
	reg := team.NewRegistry(team.DefaultInfos())
	coupa, _ := reg.Parse("coupa")

	cases := []struct {
		name, url string
		code      int
		ctype     string
	}{
		{"own team markdown", "s3://docs/coupa/avr.md", 200, "text/plain; charset=utf-8"},
		{"own team pdf", "s3://docs/coupa/spec.pdf", 200, "application/pdf"},
		{"other team", "s3://docs/hr/payroll.md", 404, ""},
		{"traversal to other team", "s3://docs/coupa/../hr/payroll.md", 404, ""},
		{"review queue", "s3://docs/review/coupa/x.json", 404, ""},
		{"other bucket", "s3://elsewhere/coupa/avr.md", 404, ""},
		{"not s3", "https://docs/coupa/avr.md", 404, ""},
		{"missing key", "s3://docs/coupa/nope.md", 404, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/v1/source?url="+url.QueryEscape(c.url), nil)
			r = r.WithContext(middleware.ContextWithScopeForTest(r.Context(), coupa, "dev@example.com"))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if rec.Code != c.code {
				t.Fatalf("code = %d, want %d (%s)", rec.Code, c.code, rec.Body)
			}
			if c.ctype != "" && rec.Header().Get("Content-Type") != c.ctype {
				t.Fatalf("content-type = %q, want %q", rec.Header().Get("Content-Type"), c.ctype)
			}
			if c.code == 200 && rec.Header().Get("Content-Security-Policy") != "sandbox" {
				t.Fatal("served without sandbox CSP")
			}
		})
	}
}

// Approve-time chunks cite upload://<id>/<file>; that link was a dead title in
// the UI. It serves the original from the caller's team, approved items only:
// a pending or rejected upload is not knowledge base content yet.
func TestSource_Upload(t *testing.T) {
	ctx := context.Background()
	store := review.NewMemoryStore()
	approved, _ := store.Enqueue(ctx, review.Item{Team: "coupa", Filename: "policy.docx", Text: "x", Original: []byte("PK-docx")})
	_ = store.SetStatus(ctx, "coupa", approved, review.Approved, "")
	pending, _ := store.Enqueue(ctx, review.Item{Team: "coupa", Filename: "draft.docx", Text: "x", Original: []byte("PK")})
	other, _ := store.Enqueue(ctx, review.Item{Team: "hr", Filename: "hr.docx", Text: "x", Original: []byte("PK")})
	_ = store.SetStatus(ctx, "hr", other, review.Approved, "")

	h := &SourceHandler{Bucket: "docs", Review: store, Log: slog.New(slog.DiscardHandler), S3: stubS3Getter{}}
	reg := team.NewRegistry(team.DefaultInfos())
	coupa, _ := reg.Parse("coupa")

	cases := []struct {
		name, url string
		code      int
	}{
		{"approved own team", "upload://" + approved + "/policy.docx", 200},
		{"pending", "upload://" + pending + "/draft.docx", 404},
		{"other team", "upload://" + other + "/hr.docx", 404},
		{"unknown id", "upload://nope/x.docx", 404},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/v1/source?url="+url.QueryEscape(c.url), nil)
			r = r.WithContext(middleware.ContextWithScopeForTest(r.Context(), coupa, "dev@example.com"))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if rec.Code != c.code {
				t.Fatalf("code = %d, want %d (%s)", rec.Code, c.code, rec.Body)
			}
			if c.code != 200 {
				return
			}
			if rec.Body.String() != "PK-docx" || rec.Header().Get("Content-Security-Policy") != "sandbox" ||
				!strings.Contains(rec.Header().Get("Content-Disposition"), `attachment; filename=policy.docx`) {
				t.Fatalf("bad response: %q %v", rec.Body, rec.Header())
			}
		})
	}
}
