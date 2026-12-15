package review

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// S3API is the subset of the S3 client the store uses; tests pass a stub.
type S3API interface {
	PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error)
	ListObjectsV2(ctx context.Context, in *s3.ListObjectsV2Input, opts ...func(*s3.Options)) (*s3.ListObjectsV2Output, error)
	DeleteObject(ctx context.Context, in *s3.DeleteObjectInput, opts ...func(*s3.Options)) (*s3.DeleteObjectOutput, error)
}

// S3Store keeps one JSON object per item at review/<team>/<id>.json in the
// docs bucket, which outlives the nightly teardown. It holds no state of its
// own, so a restarted chat-api sees exactly what the bucket holds. The review/
// prefix is outside every team prefix, so the reseed Job never indexes it.
type S3Store struct {
	api    S3API
	bucket string
}

func NewS3Store(api S3API, bucket string) *S3Store { return &S3Store{api: api, bucket: bucket} }

// record is the stored shape: Item hides Text from the API, the bucket keeps it.
type record struct {
	Item
	Text string `json:"text"`
}

func itemKey(team, id string) string { return "review/" + team + "/" + id + ".json" }

// originalKey sits under review/ (the queue's IAM grant covers it) but outside
// review/<team>/, which List reads as JSON items. Team slugs are a fixed
// registry, none named "originals".
func originalKey(team, id string) string { return "review/originals/" + team + "/" + id }

// Enqueue writes the original before the item, so a listed item always has
// its original; a failed item write leaves only an unreachable stray file.
func (s *S3Store) Enqueue(ctx context.Context, it Item) (string, error) {
	it = newItem(it)
	if len(it.Original) > 0 {
		key := originalKey(it.Team, it.ID)
		if _, err := s.api.PutObject(ctx, &s3.PutObjectInput{
			Bucket: aws.String(s.bucket), Key: aws.String(key), Body: bytes.NewReader(it.Original),
		}); err != nil {
			return "", fmt.Errorf("review: write %s/%s: %w", s.bucket, key, err)
		}
	}
	it.Original = nil
	if err := s.put(ctx, it); err != nil {
		return "", err
	}
	return it.ID, nil
}

// Original reads the file back. A rejected item's original is an empty object
// (see SetStatus), which reads as not found.
func (s *S3Store) Original(ctx context.Context, team, id string) ([]byte, error) {
	key := originalKey(team, id)
	out, err := s.api.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)})
	if err != nil {
		var nsk *types.NoSuchKey
		if errors.As(err, &nsk) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("review: read %s/%s: %w", s.bucket, key, err)
	}
	defer out.Body.Close()
	b, err := io.ReadAll(out.Body)
	if err != nil {
		return nil, fmt.Errorf("review: read %s/%s: %w", s.bucket, key, err)
	}
	if len(b) == 0 {
		return nil, ErrNotFound
	}
	return b, nil
}

// ponytail: one GetObject per item; fine for a demo queue, add an index object if it grows past a few hundred.
func (s *S3Store) List(ctx context.Context, team string) ([]Item, error) {
	var out []Item
	var token *string
	for {
		page, err := s.api.ListObjectsV2(ctx, &s3.ListObjectsV2Input{
			Bucket: aws.String(s.bucket), Prefix: aws.String("review/" + team + "/"), ContinuationToken: token,
		})
		if err != nil {
			return nil, fmt.Errorf("review: list %s/review/%s: %w", s.bucket, team, err)
		}
		for _, o := range page.Contents {
			it, err := s.read(ctx, aws.ToString(o.Key))
			if err != nil {
				return nil, err
			}
			it.Text = ""
			out = append(out, it)
		}
		if !aws.ToBool(page.IsTruncated) {
			break
		}
		token = page.NextContinuationToken
	}
	sortNewestFirst(out)
	return out, nil
}

func (s *S3Store) Get(ctx context.Context, team, id string) (Item, error) {
	return s.read(ctx, itemKey(team, id))
}

// ponytail: read-then-write, so two admins deciding the same item at once can both win; add an If-Match on the ETag if that ever matters.
func (s *S3Store) SetStatus(ctx context.Context, team, id string, st Status, reason string) error {
	it, err := s.Get(ctx, team, id)
	if err != nil {
		return err
	}
	if it.Status != Pending {
		return ErrNotPending
	}
	if st == Rejected {
		// Emptied, not deleted: chat-api has no DeleteObject on review/, and
		// a refused document's content must not stay in the bucket.
		key := originalKey(team, id)
		if _, err := s.api.PutObject(ctx, &s3.PutObjectInput{
			Bucket: aws.String(s.bucket), Key: aws.String(key), Body: bytes.NewReader(nil),
		}); err != nil {
			return fmt.Errorf("review: clear %s/%s: %w", s.bucket, key, err)
		}
	}
	return s.put(ctx, decide(it, st, reason))
}

// Publish writes an approved upload under its team prefix, where the reseed
// Job picks it up; see UploadKey and Document.
func (s *S3Store) Publish(ctx context.Context, it Item) error {
	_, err := s.api.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(s.bucket), Key: aws.String(UploadKey(it)),
		Body: bytes.NewReader([]byte(Document(it))), ContentType: aws.String("text/markdown"),
	})
	if err != nil {
		return fmt.Errorf("review: publish %s/%s: %w", s.bucket, UploadKey(it), err)
	}
	return nil
}

// Unpublish removes an approved upload whose approval did not stick, so the
// reseed does not resurrect a document that ends up rejected.
func (s *S3Store) Unpublish(ctx context.Context, it Item) error {
	if _, err := s.api.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.bucket), Key: aws.String(UploadKey(it)),
	}); err != nil {
		return fmt.Errorf("review: unpublish %s/%s: %w", s.bucket, UploadKey(it), err)
	}
	return nil
}

func (s *S3Store) put(ctx context.Context, it Item) error {
	b, err := json.Marshal(record{Item: it, Text: it.Text})
	if err != nil {
		return fmt.Errorf("review: encode %s: %w", it.ID, err)
	}
	key := itemKey(it.Team, it.ID)
	if _, err := s.api.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(s.bucket), Key: aws.String(key),
		Body: bytes.NewReader(b), ContentType: aws.String("application/json"),
	}); err != nil {
		return fmt.Errorf("review: write %s/%s: %w", s.bucket, key, err)
	}
	return nil
}

func (s *S3Store) read(ctx context.Context, key string) (Item, error) {
	out, err := s.api.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)})
	if err != nil {
		var nsk *types.NoSuchKey
		if errors.As(err, &nsk) {
			return Item{}, ErrNotFound
		}
		return Item{}, fmt.Errorf("review: read %s/%s: %w", s.bucket, key, err)
	}
	defer out.Body.Close()
	b, err := io.ReadAll(out.Body)
	if err != nil {
		return Item{}, fmt.Errorf("review: read %s/%s: %w", s.bucket, key, err)
	}
	var rec record
	if err := json.Unmarshal(b, &rec); err != nil {
		return Item{}, fmt.Errorf("review: decode %s/%s: %w", s.bucket, key, err)
	}
	rec.Item.Text = rec.Text
	return rec.Item, nil
}
