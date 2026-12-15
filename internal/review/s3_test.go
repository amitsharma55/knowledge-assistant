package review

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// stubS3 is an in-memory bucket. It pages ListObjectsV2 two keys at a time so
// the store's continuation handling is exercised.
type stubS3 struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func newStubS3() *stubS3 { return &stubS3{objects: map[string][]byte{}} }

func (s *stubS3) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	b, err := io.ReadAll(in.Body)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[aws.ToString(in.Key)] = b
	return &s3.PutObjectOutput{}, nil
}

func (s *stubS3) GetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.objects[aws.ToString(in.Key)]
	if !ok {
		return nil, &types.NoSuchKey{}
	}
	return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(b))}, nil
}

func (s *stubS3) DeleteObject(_ context.Context, in *s3.DeleteObjectInput, _ ...func(*s3.Options)) (*s3.DeleteObjectOutput, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.objects, aws.ToString(in.Key))
	return &s3.DeleteObjectOutput{}, nil
}

func (s *stubS3) ListObjectsV2(_ context.Context, in *s3.ListObjectsV2Input, _ ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var keys []string
	for k := range s.objects {
		if strings.HasPrefix(k, aws.ToString(in.Prefix)) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	start := 0
	if tok := aws.ToString(in.ContinuationToken); tok != "" {
		start = sort.SearchStrings(keys, tok)
	}
	end := min(start+2, len(keys))
	out := &s3.ListObjectsV2Output{IsTruncated: aws.Bool(end < len(keys))}
	for _, k := range keys[start:end] {
		out.Contents = append(out.Contents, types.Object{Key: aws.String(k)})
	}
	if end < len(keys) {
		out.NextContinuationToken = aws.String(keys[end])
	}
	return out, nil
}

func TestS3Store_EnqueueWritesTeamKey(t *testing.T) {
	stub := newStubS3()
	id, err := NewS3Store(stub, "bkt").Enqueue(context.Background(), Item{Team: "coupa", Filename: "a.pdf", Text: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	raw, ok := stub.objects["review/coupa/"+id+".json"]
	if !ok {
		t.Fatalf("no object at review/coupa/%s.json; have %v", id, stub.objects)
	}
	var rec map[string]any
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatal(err)
	}
	if rec["text"] != "hello" || rec["status"] != "pending" {
		t.Fatalf("stored record = %s", raw)
	}
}

func TestS3Store_NewInstanceSeesItems(t *testing.T) {
	stub := newStubS3()
	ctx := context.Background()
	t0 := time.Now()
	first := NewS3Store(stub, "bkt")
	var ids []string
	for i, name := range []string{"a.pdf", "b.pdf", "c.pdf"} {
		id, err := first.Enqueue(ctx, Item{Team: "coupa", Filename: name, Text: "t-" + name, CreatedAt: t0.Add(time.Duration(i) * time.Second)})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	_, _ = first.Enqueue(ctx, Item{Team: "star", Filename: "other.pdf"})

	restarted := NewS3Store(stub, "bkt")
	list, err := restarted.List(ctx, "coupa")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0].Filename != "c.pdf" || list[2].Filename != "a.pdf" {
		t.Fatalf("want 3 coupa items newest first, got %+v", list)
	}
	got, err := restarted.Get(ctx, "coupa", ids[1])
	if err != nil {
		t.Fatal(err)
	}
	if got.Text != "t-b.pdf" || got.Status != Pending {
		t.Fatalf("Get = %+v", got)
	}
}

func TestS3Store_GetOtherTeamNotFound(t *testing.T) {
	s := NewS3Store(newStubS3(), "bkt")
	ctx := context.Background()
	id, _ := s.Enqueue(ctx, Item{Team: "coupa", Filename: "a.pdf"})
	if _, err := s.Get(ctx, "star", id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if err := s.SetStatus(ctx, "star", id, Approved, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetStatus err = %v, want ErrNotFound", err)
	}
}

func TestS3Store_SetStatusRejectClearsText(t *testing.T) {
	stub := newStubS3()
	s := NewS3Store(stub, "bkt")
	ctx := context.Background()
	id, _ := s.Enqueue(ctx, Item{Team: "coupa", Filename: "a.pdf", Text: "secret"})
	if err := s.SetStatus(ctx, "coupa", id, Rejected, "dup"); err != nil {
		t.Fatal(err)
	}
	var rec map[string]any
	_ = json.Unmarshal(stub.objects["review/coupa/"+id+".json"], &rec)
	if rec["text"] != "" || rec["reason"] != "dup" || rec["status"] != "rejected" {
		t.Fatalf("stored record = %v", rec)
	}
	if err := s.SetStatus(ctx, "coupa", id, Approved, ""); !errors.Is(err, ErrNotPending) {
		t.Fatalf("second SetStatus err = %v, want ErrNotPending", err)
	}
}

func TestS3Store_PublishWritesUploadDoc(t *testing.T) {
	stub := newStubS3()
	it := Item{ID: "ID", Team: "coupa", Filename: "a.pdf", Text: "body"}
	if err := NewS3Store(stub, "bkt").Publish(context.Background(), it); err != nil {
		t.Fatal(err)
	}
	if got := string(stub.objects["coupa/uploads/ID.md"]); got != Document(it) {
		t.Fatalf("published = %q, want %q", got, Document(it))
	}
}

func TestS3Store_UnpublishDeletesUploadDoc(t *testing.T) {
	stub := newStubS3()
	s := NewS3Store(stub, "bkt")
	it := Item{ID: "ID", Team: "coupa", Filename: "a.pdf", Text: "body"}
	_ = s.Publish(context.Background(), it)
	if err := s.Unpublish(context.Background(), it); err != nil {
		t.Fatal(err)
	}
	if _, ok := stub.objects["coupa/uploads/ID.md"]; ok {
		t.Fatal("upload doc still present after Unpublish")
	}
}

// The original lives beside the queue, not in review/<team>/, which List
// decodes as JSON; a reject empties it so refused content is not kept.
func TestS3Store_OriginalRoundTripAndRejectClears(t *testing.T) {
	ctx := context.Background()
	api := newStubS3()
	s := NewS3Store(api, "docs")
	id, err := s.Enqueue(ctx, Item{Team: "coupa", Filename: "a.pdf", Text: "x", Original: []byte("%PDF-1.7")})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.Original(ctx, "coupa", id); err != nil || string(got) != "%PDF-1.7" {
		t.Fatalf("original = %q, %v", got, err)
	}
	if _, err := s.Original(ctx, "star", id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other team err = %v, want ErrNotFound", err)
	}
	if items, err := s.List(ctx, "coupa"); err != nil || len(items) != 1 {
		t.Fatalf("list = %d items, %v", len(items), err)
	}
	if err := s.SetStatus(ctx, "coupa", id, Rejected, ""); err != nil {
		t.Fatal(err)
	}
	if b := api.objects["review/originals/coupa/"+id]; len(b) != 0 {
		t.Fatalf("rejected original still holds %d bytes", len(b))
	}
	if _, err := s.Original(ctx, "coupa", id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rejected err = %v, want ErrNotFound", err)
	}
}
