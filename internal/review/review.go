// Package review holds documents uploaded for the knowledge base between the
// PII scan and admin approval. Nothing here is indexed; promotion to the index
// happens in the admin handler on approval. The Store interface is the seam:
// MemoryStore is the demo backend, and an S3-backed durable store drops in for
// production without changing callers.
package review

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/example/knowledge-assistant/internal/pii"
	"github.com/google/uuid"
)

type Status string

const (
	Pending  Status = "pending"
	Approved Status = "approved"
	Rejected Status = "rejected"
)

var (
	ErrNotFound   = errors.New("review: item not found")
	ErrNotPending = errors.New("review: item already decided")
)

type Item struct {
	ID       string `json:"id"`
	Team     string `json:"team"`
	Uploader string `json:"uploader"`
	Filename string `json:"filename"`
	Text     string `json:"-"` // extracted text for ingest; not sent to the UI
	// Original is the uploaded file as submitted, so the reviewer can see
	// layout, tables and images the extracted text drops. Only Enqueue reads
	// it; Get and List leave it empty (it can be 25 MB): use Store.Original.
	Original  []byte        `json:"-"`
	Findings  []pii.Finding `json:"findings"`
	Status    Status        `json:"status"`
	Bytes     int           `json:"bytes"`
	CreatedAt time.Time     `json:"createdAt"`
	Note      string        `json:"note,omitempty"` // uploader's "what should this answer", for the reviewer
	Reason    string        `json:"reason,omitempty"`
	DecidedAt time.Time     `json:"decidedAt,omitzero"`
}

// Store methods take the caller's team so an id from another team reads as
// ErrNotFound: an admin can never approve or preview another team's upload by
// guessing or copying its id.
type Store interface {
	Enqueue(ctx context.Context, it Item) (string, error)
	// List returns every item of the team, any status, newest first: admins
	// filter to pending, uploaders to their own.
	List(ctx context.Context, team string) ([]Item, error)
	Get(ctx context.Context, team, id string) (Item, error)
	// SetStatus records a decision once; a decided item returns ErrNotPending.
	// Rejected drops the text and the original so a document refused for its
	// content is not kept around.
	SetStatus(ctx context.Context, team, id string, s Status, reason string) error
	// Original returns the uploaded file; ErrNotFound for another team's id,
	// a rejected item, or one queued before originals were kept.
	Original(ctx context.Context, team, id string) ([]byte, error)
}

// UploadPageID is the PageID an approved upload is indexed under. It equals
// what the reseed indexer derives from UploadKey (key minus "<team>/" and
// ".md"), so a same-day reseed overwrites the approve-time chunks instead of
// duplicating them: chunk doc ids hash team, page id, section and text.
func UploadPageID(id string) string { return "uploads/" + id }

// UploadKey is where an approved upload lives in the docs bucket. It sits
// under the team prefix, which the reseed Job indexes, so approval outlives
// the disposable index.
func UploadKey(it Item) string { return it.Team + "/uploads/" + it.ID + ".md" }

// Body is the markdown that gets indexed. Extracted text rarely has an H1, and
// without one the reseed would title the doc "uploads/<uuid>"; the filename
// H1 gives the same title at approve time and at reseed.
// The docx/PDF extractors flatten to one line, so a leading "#" there is not
// a heading: kept, the chunker reads the whole doc as a title and indexes
// nothing. Only multi-line text keeps its own H1.
func Body(it Item) string {
	if strings.HasPrefix(it.Text, "# ") && strings.Contains(it.Text, "\n") {
		return it.Text
	}
	text := it.Text
	if !strings.Contains(text, "\n") {
		text = strings.TrimLeft(text, "# ")
	}
	return "# " + it.Filename + "\n\n" + text
}

// Document is the S3 object for an approved upload: front matter carries the
// upload:// citation URL the approve-time index used, then the Body.
func Document(it Item) string {
	return "---\nurl: upload://" + it.ID + "/" + it.Filename + "\n---\n" + Body(it)
}

func sortNewestFirst(items []Item) {
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.After(items[j].CreatedAt) })
}

type memoryStore struct {
	mu        sync.Mutex
	items     map[string]Item
	originals map[string][]byte
}

func NewMemoryStore() Store {
	return &memoryStore{items: map[string]Item{}, originals: map[string][]byte{}}
}

func (m *memoryStore) Enqueue(_ context.Context, it Item) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	it = newItem(it)
	if len(it.Original) > 0 {
		m.originals[it.ID] = it.Original
	}
	it.Original = nil
	m.items[it.ID] = it
	return it.ID, nil
}

func (m *memoryStore) Original(_ context.Context, team, id string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.originals[id]
	if !ok || m.items[id].Team != team {
		return nil, ErrNotFound
	}
	return b, nil
}

func (m *memoryStore) List(_ context.Context, team string) ([]Item, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Item
	for _, it := range m.items {
		if it.Team == team {
			out = append(out, it)
		}
	}
	sortNewestFirst(out)
	return out, nil
}

func (m *memoryStore) Get(_ context.Context, team, id string) (Item, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	it, ok := m.items[id]
	if !ok || it.Team != team {
		return Item{}, ErrNotFound
	}
	return it, nil
}

func (m *memoryStore) SetStatus(_ context.Context, team, id string, s Status, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	it, ok := m.items[id]
	if !ok || it.Team != team {
		return ErrNotFound
	}
	if it.Status != Pending {
		return ErrNotPending
	}
	m.items[id] = decide(it, s, reason)
	if s == Rejected {
		delete(m.originals, id)
	}
	return nil
}

func decide(it Item, s Status, reason string) Item {
	it.Status, it.Reason, it.DecidedAt = s, reason, time.Now()
	if s == Rejected {
		it.Text = ""
	}
	return it
}

// newItem fills defaults and cleans the filename. The filename is written into
// the published document's front matter and H1, so a control character from a
// crafted multipart header could inject front-matter keys (a forged citation
// url) that the reviewer's preview never shows.
func newItem(it Item) Item {
	it.Filename = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, it.Filename)
	if it.ID == "" {
		it.ID = uuid.NewString()
	}
	it.Status = Pending
	if it.CreatedAt.IsZero() {
		it.CreatedAt = time.Now()
	}
	return it
}
