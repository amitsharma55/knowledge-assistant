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
type SourceHandler struct {
	S3     S3Getter
	Bucket string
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

	// Markdown shows as text rather than downloading; .docx cannot render in
	// a browser, so it downloads. The bytes may be an uploader's: nosniff and a
	// sandbox CSP keep a crafted file from running as this origin.
	disp, ctype := "inline", "text/plain; charset=utf-8"
	switch strings.ToLower(path.Ext(key)) {
	case ".pdf":
		ctype = "application/pdf"
	case ".docx":
		disp, ctype = "attachment", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": path.Base(key)}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	_, _ = io.Copy(w, out.Body)
}
