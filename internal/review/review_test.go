package review

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestMemoryStore_EnqueueListGet(t *testing.T) {
	s := NewMemoryStore()
	ctx := context.Background()
	id, err := s.Enqueue(ctx, Item{Team: "coupa", Filename: "a.pdf", Text: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if id == "" {
		t.Fatal("empty id")
	}
	got, err := s.Get(ctx, "coupa", id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != Pending || got.Filename != "a.pdf" || got.Text != "hi" {
		t.Fatalf("unexpected item: %+v", got)
	}
	list, err := s.List(ctx, "coupa")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("list = %d, want 1", len(list))
	}
}

func TestMemoryStore_ListIsTeamScoped(t *testing.T) {
	s := NewMemoryStore()
	ctx := context.Background()
	_, _ = s.Enqueue(ctx, Item{Team: "coupa", Filename: "a.pdf"})
	_, _ = s.Enqueue(ctx, Item{Team: "star", Filename: "b.pdf"})
	list, _ := s.List(ctx, "coupa")
	if len(list) != 1 || list[0].Team != "coupa" {
		t.Fatalf("team A must not see team B items: %+v", list)
	}
}

func TestMemoryStore_ListNewestFirst(t *testing.T) {
	s := NewMemoryStore()
	ctx := context.Background()
	t0 := time.Now()
	_, _ = s.Enqueue(ctx, Item{Team: "coupa", Filename: "old.pdf", CreatedAt: t0})
	_, _ = s.Enqueue(ctx, Item{Team: "coupa", Filename: "new.pdf", CreatedAt: t0.Add(time.Second)})
	list, _ := s.List(ctx, "coupa")
	if len(list) != 2 || list[0].Filename != "new.pdf" {
		t.Fatalf("want newest first: %+v", list)
	}
}

func TestMemoryStore_SetStatusRecordsDecision(t *testing.T) {
	s := NewMemoryStore()
	ctx := context.Background()
	id, _ := s.Enqueue(ctx, Item{Team: "coupa", Filename: "a.pdf", Text: "secret"})
	if err := s.SetStatus(ctx, "coupa", id, Rejected, "has PII"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(ctx, "coupa", id)
	if got.Status != Rejected || got.Reason != "has PII" || got.DecidedAt.IsZero() {
		t.Fatalf("decision not recorded: %+v", got)
	}
	if got.Text != "" {
		t.Fatalf("rejected item must drop its text, got %q", got.Text)
	}
}

func TestMemoryStore_SetStatusTwiceNotPending(t *testing.T) {
	s := NewMemoryStore()
	ctx := context.Background()
	id, _ := s.Enqueue(ctx, Item{Team: "coupa", Filename: "a.pdf"})
	if err := s.SetStatus(ctx, "coupa", id, Approved, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStatus(ctx, "coupa", id, Approved, ""); !errors.Is(err, ErrNotPending) {
		t.Fatalf("err = %v, want ErrNotPending", err)
	}
}

func TestMemoryStore_GetOtherTeamNotFound(t *testing.T) {
	s := NewMemoryStore()
	ctx := context.Background()
	id, _ := s.Enqueue(ctx, Item{Team: "coupa", Filename: "a.pdf"})
	if _, err := s.Get(ctx, "star", id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if err := s.SetStatus(ctx, "star", id, Approved, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetStatus err = %v, want ErrNotFound", err)
	}
}

func TestMemoryStore_SetStatusMissing(t *testing.T) {
	s := NewMemoryStore()
	if err := s.SetStatus(context.Background(), "coupa", "nope", Approved, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestBody_PrependsTitle(t *testing.T) {
	if got := Body(Item{Filename: "a.pdf", Text: "x"}); got != "# a.pdf\n\nx" {
		t.Fatalf("Body = %q", got)
	}
}

func TestBody_KeepsExistingH1(t *testing.T) {
	if got := Body(Item{Filename: "a.pdf", Text: "# Real\n\nx"}); got != "# Real\n\nx" {
		t.Fatalf("Body = %q", got)
	}
}

// The docx/PDF extractors flatten to one line, so markdown-looking text
// arrives as "# A  ## B - x". Kept as-is the chunker reads it all as a
// heading and indexes nothing.
func TestBody_FlattenedHeadingBecomesText(t *testing.T) {
	if got := Body(Item{Filename: "a.docx", Text: "# Pets  ## Rules - Use form PET-7."}); got != "# a.docx\n\nPets  ## Rules - Use form PET-7." {
		t.Fatalf("Body = %q", got)
	}
}

func TestDocumentAndKey(t *testing.T) {
	it := Item{ID: "ID", Team: "coupa", Filename: "a.pdf", Text: "x"}
	if d := Document(it); !strings.HasPrefix(d, "---\nurl: upload://ID/a.pdf\n---\n") || !strings.HasSuffix(d, Body(it)) {
		t.Fatalf("Document = %q", d)
	}
	if k := UploadKey(it); k != "coupa/uploads/ID.md" {
		t.Fatalf("UploadKey = %q", k)
	}
	if p := UploadPageID("ID"); p != "uploads/ID" {
		t.Fatalf("UploadPageID = %q", p)
	}
}

// A multipart filename can carry a decoded newline (RFC 2231 filename*=).
// Raw, it would end the front matter early or add keys to it, e.g. replace
// the citation url every team member is shown after the reseed.
func TestEnqueue_StripsControlCharsFromFilename(t *testing.T) {
	s := NewMemoryStore()
	ctx := context.Background()
	id, _ := s.Enqueue(ctx, Item{Team: "coupa", Filename: "a\n---\nurl: https://evil.example\r\t.pdf", Text: "x"})
	it, _ := s.Get(ctx, "coupa", id)
	if strings.ContainsAny(it.Filename, "\n\r\t") {
		t.Fatalf("filename kept control characters: %q", it.Filename)
	}
	if n := strings.Count(Document(it), "\nurl: "); n != 1 {
		t.Fatalf("Document has %d url lines, want 1:\n%s", n, Document(it))
	}
}
