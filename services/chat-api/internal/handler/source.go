package handler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/example/knowledge-assistant/internal/review"
)

// S3Getter is the one S3 call SourceHandler makes.
type S3Getter interface {
	GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error)
}

// SourceHandler serves the document a citation came from. Citations used to
// link to front-matter URLs on systems the demo does not have, and S3-indexed
// files to s3:// URLs no browser opens, so every Sources link was dead. The
// citation's s3:// URL is the real source; this streams it back.
//
// The bucket is fixed and the key must sit under the caller's team prefix:
// the URL comes from the client, so without both checks any user could read
// another team's corpus or the review queue.
//
// Approved uploads are cited as upload://<id>/<file>, the URL the approve-time
// index and the reseed share; that resolves to the original file through the
// review store, which is keyed by team.
type SourceHandler struct {
	S3     S3Getter
	Bucket string
	Review review.Store
	Log    *slog.Logger
}

func (h *SourceHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	team, ok := teamOf(w, r)
	if !ok {
		return
	}
	u, err := url.Parse(r.URL.Query().Get("url"))
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if u.Scheme == "upload" {
		h.serveUpload(w, r, team, u.Host)
		return
	}
	// path.Clean folds "coupa/../hr/x" so it cannot pass the prefix check.
	key := strings.TrimPrefix(path.Clean("/"+u.Path), "/")
	if u.Scheme != "s3" || u.Host != h.Bucket || !strings.HasPrefix(key, team+"/") {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	out, err := h.S3.GetObject(r.Context(), &s3.GetObjectInput{Bucket: aws.String(h.Bucket), Key: aws.String(key)})
	if err != nil {
		var nsk *types.NoSuchKey
		if errors.As(err, &nsk) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		h.Log.Error("source: get object", "key", key, "err", err)
		http.Error(w, "could not read source", http.StatusInternalServerError)
		return
	}
	defer out.Body.Close()
	setSourceHeaders(w, path.Base(key))
	_, _ = io.Copy(w, out.Body)
}

// serveUpload checks status as well as team: a pending or rejected upload's
// original is still stored but is not knowledge base content.
func (h *SourceHandler) serveUpload(w http.ResponseWriter, r *http.Request, team, id string) {
	if h.Review == nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	it, err := h.Review.Get(r.Context(), team, id)
	if err != nil || it.Status != review.Approved {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	b, err := h.Review.Original(r.Context(), team, id)
	if errors.Is(err, review.ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		h.Log.Error("source: read upload original", "id", id, "err", err)
		http.Error(w, "could not read source", http.StatusInternalServerError)
		return
	}
	setSourceHeaders(w, it.Filename)
	_, _ = w.Write(b)
}

func setSourceHeaders(w http.ResponseWriter, filename string) {
	// Markdown shows as text rather than downloading; .docx cannot render in
	// a browser, so it downloads. The bytes may be an uploader's: nosniff and a
	// sandbox CSP keep a crafted file from running as this origin.
	disp, ctype := "inline", "text/plain; charset=utf-8"
	switch strings.ToLower(path.Ext(filename)) {
	case ".pdf":
		ctype = "application/pdf"
	case ".docx":
		disp, ctype = "attachment", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": filename}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
}
