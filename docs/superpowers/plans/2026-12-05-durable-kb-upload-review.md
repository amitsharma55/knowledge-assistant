# Durable KB Upload Review Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make "Save to KB" uploads survive restarts and reseeds: a durable S3-backed review queue, approved documents written to S3 so the reseed Job re-indexes them, a text preview and reject reason for the admin, and a "My submissions" status list for the uploader.

**Architecture:** The `review.Store` seam from the 2026-09-15 design gets its planned `S3Store`: each item is one JSON object at `review/<team>/<id>.json` in the foundation docs bucket. Approval indexes the document (as today), then writes `<team>/uploads/<id>.md`, which the reseed Job already picks up because it indexes every object under `<team>/`. The approve-time index uses the same PageID and body the reseed will produce, so a same-day reseed overwrites rather than duplicates the chunks. With no bucket configured, chat-api keeps the in-memory store (local dev default).

**Tech Stack:** Go (chi, aws-sdk-go-v2 S3), React + Vitest, Terraform (foundation IAM, `terraform test`), Kustomize manifests rendered by `deploy/k8s/deploy.sh`.

**Spec:** `docs/superpowers/specs/2026-09-15-kb-upload-review-pii-design.md` (the flow, PII gate, and the `S3Store` seam), plus the Decisions section below. These decisions were settled when choosing option B on 2026-12-05.

## Decisions

- **Queue store:** S3, not DynamoDB. Key `review/<team>/<id>.json` holds the full item including extracted text. `KA_REVIEW_BUCKET` set means `S3Store`. Unset means `MemoryStore` plus a startup warning.
- **Approved doc:** `<team>/uploads/<id>.md`, containing front matter `url: upload://<id>/<filename>` and then the body. The body is the extracted text, prefixed with `# <filename>\n\n` unless it already starts with `# `. The H1 makes `chunker.Title` give the filename at both approve time and reseed time.
- **Approve-time page:** `PageID = "uploads/" + id` and `Markdown = body`. This is the PageID that `s3Page` in the indexer derives from the key, and `docID(team, pageID, section, text)` then matches, so a reseed overwrites rather than duplicates.
- **Approve order:** index, then publish to S3, then set status. A publish failure returns 502, and the item stays pending and retryable (re-indexing the same docIDs is idempotent). A later reject leaves stale chunks only until the next reseed, so the failure heals itself. Publish-first would instead leave a durable object for a rejected doc.
- **Reject:** stores `reason` and clears `Text`, so a doc rejected for sensitive content doesn't sit in S3. The JSON object stays as the audit and status record for the uploader.
- **Team scoping:** `Get` and `SetStatus` take the caller's team. An id from another team is `ErrNotFound`, which the handler returns as 404. This fixes the current hole where an admin could approve another team's item by id.
- **"My submissions":** `GET /v1/uploads/mine` filters the team's items by uploader, newest first, capped at 20.
- **Local dev:** optional LocalStack bucket (`make review-bucket-local`). `make seed` still indexes only `fixtures/`, so locally approved docs disappear on reseed. That's accepted, and `.env.example` says so.

## Global Constraints

- Errors wrap with a package prefix: `fmt.Errorf("review: <context>: %w", err)`. Operator-facing errors say how to fix the problem.
- Tests use `httptest` and hand-written `stubX` types in `*_test.go`, with no mocking libraries.
- Terraform values come from tfvars, never literals in `.tf`. Bucket ARNs come from `module.docs_bucket.arn`. `make tf-check` must pass.
- Never run `terraform apply/destroy/init` against the real backend.
- Team is never inferred: the team on every store call comes from `middleware.ScopeFromContext`.
- Comments explain why, not what.
- Commit subjects are imperative sentences with no prefix. Never `git push`.

## Review Focus

1. **Admin acts on another team's id:** must get 404 and must not index anything (Task 3, `TestAdmin_Approve_OtherTeam404`).
2. **Approve or reject an item that is already decided:** must get 409 and must not index again (Task 3, `TestAdmin_Approve_NotPending409`).
3. **Same-day reseed after an approval:** must produce no duplicate chunks. PageID and body must match `s3Page` (Task 1, `TestS3Page_MatchesApprovedUpload`).
4. **chat-api restarts with pending items:** they must still be listed. `S3Store` reads state only from S3, with no cache (Task 2, `TestS3Store_NewInstanceSeesItems`).
5. **The extracted text has no H1, or starts with its own `# Heading`:** the title must be correct and there must be no double H1 (Task 1, `TestBody_*`).

---

### Task 1: Team-scoped Store, reject reason, upload document helpers

**Files:**
- Modify: `internal/review/review.go`
- Modify: `internal/review/review_test.go`
- Modify: `services/ingestion/cmd/indexer/main_test.go`
- Modify (call sites only, so the build compiles): `services/chat-api/internal/handler/admin.go`, `services/chat-api/internal/handler/admin_test.go`

**Interfaces:**
- Produces:
  ```go
  // Item gains:
  Reason    string    `json:"reason,omitempty"`
  DecidedAt time.Time `json:"decidedAt,omitempty"`

  var ErrNotPending = errors.New("review: item already decided")

  type Store interface {
      Enqueue(ctx context.Context, it Item) (string, error)
      List(ctx context.Context, team string) ([]Item, error)        // ALL statuses, team-scoped, newest CreatedAt first
      Get(ctx context.Context, team, id string) (Item, error)       // ErrNotFound if missing or in another team
      SetStatus(ctx context.Context, team, id string, s Status, reason string) error
      // ErrNotFound as Get; ErrNotPending if the item is not Pending; sets DecidedAt;
      // Rejected also clears Text.
  }

  func Body(it Item) string        // "# <Filename>\n\n" + Text unless Text starts with "# "
  func Document(it Item) string    // "---\nurl: upload://<id>/<filename>\n---\n" + Body(it)
  func UploadKey(it Item) string   // "<team>/uploads/<id>.md"
  func UploadPageID(id string) string // "uploads/" + id
  ```

- [ ] **Step 1: Write failing tests in `internal/review/review_test.go`.** Update the existing MemoryStore tests to the new signatures. `List` now returns decided items too, so `TestMemoryStore_SetStatusRemovesFromPendingList` becomes `TestMemoryStore_SetStatusRecordsDecision`, which asserts Status, Reason, non-zero DecidedAt and, for Rejected, `Text == ""`. Add:
  - `TestMemoryStore_GetOtherTeamNotFound`: enqueue in `coupa`; `Get(ctx, "star", id)` returns `errors.Is(err, ErrNotFound)`.
  - `TestMemoryStore_SetStatusTwiceNotPending`: approve, then approve again, and the second call returns `ErrNotPending`.
  - `TestMemoryStore_ListNewestFirst`: two items with CreatedAt t and t+1s come back newest first.
  - `TestBody_PrependsTitle`: `Body(Item{Filename: "a.pdf", Text: "x"}) == "# a.pdf\n\nx"`.
  - `TestBody_KeepsExistingH1`: `Body(Item{Filename: "a.pdf", Text: "# Real\n\nx"}) == "# Real\n\nx"`.
  - `TestDocumentAndKey`: `Document` starts with `"---\nurl: upload://ID/a.pdf\n---\n"`, and `UploadKey` returns `"coupa/uploads/ID.md"`.

- [ ] **Step 2: Run** `go test ./internal/review`. Expect a compile failure or FAIL.

- [ ] **Step 3: Implement** the interface change and helpers in `review.go`, and update `memoryStore`. In `admin.go`, change the call sites to pass `scope.Team().Slug()`. `List` in `AdminHandler.List` must now keep only `Status == Pending` items. Leave the rest of the admin behavior for Task 3.

- [ ] **Step 4: Write `TestS3Page_MatchesApprovedUpload` in `services/ingestion/cmd/indexer/main_test.go`.** Build `it := review.Item{ID: "ID", Team: "coupa", Filename: "a.pdf", Text: "body"}` and `d := s3src.Doc{Key: review.UploadKey(it), Text: review.Document(it)}`. Then `p := s3Page("bkt", "coupa/", d)`. Assert:
  - `p.ID == review.UploadPageID("ID")`
  - `p.Markdown == review.Body(it)`
  - `p.Title == "a.pdf"`
  - `p.WebURL == "upload://ID/a.pdf"`

- [ ] **Step 5: Run** `go test ./internal/review ./services/ingestion/... ./services/chat-api/...` and `go vet ./...`. Expect PASS.

- [ ] **Step 6: Commit.** Subject: "Scope review lookups to the caller's team and record decisions".

---

### Task 2: S3Store

**Files:**
- Create: `internal/review/s3.go`
- Create: `internal/review/s3_test.go`

**Interfaces:**
- Consumes: `Store`, `Item`, `Document`, `UploadKey` from Task 1.
- Produces:
  ```go
  type S3API interface {
      PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
      GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error)
      ListObjectsV2(ctx context.Context, in *s3.ListObjectsV2Input, opts ...func(*s3.Options)) (*s3.ListObjectsV2Output, error)
  }
  func NewS3Store(api S3API, bucket string) *S3Store   // *S3Store implements Store
  func (s *S3Store) Publish(ctx context.Context, it Item) error // PutObject UploadKey(it) = Document(it), ContentType text/markdown
  ```

- [ ] **Step 1: Write failing tests** using a hand-written `stubS3`: a map from key to bytes that implements `S3API`. `GetObject` on a missing key returns `*types.NoSuchKey`. `ListObjectsV2` filters by Prefix and pages two keys at a time, so the test exercises the continuation token. Tests:
  - `TestS3Store_EnqueueWritesTeamKey`: after Enqueue, the stub holds `review/coupa/<id>.json`, and its JSON includes the text.
  - `TestS3Store_NewInstanceSeesItems`: Enqueue three items via one `S3Store`. A second `NewS3Store(sameStub, bucket)` lists all three, newest first, with `Text` filled by `Get`.
  - `TestS3Store_GetOtherTeamNotFound`: `ErrNotFound`.
  - `TestS3Store_SetStatusRejectClearsText`: after Reject, the stored JSON has an empty text, the reason, and status `rejected`. A second SetStatus returns `ErrNotPending`.
  - `TestS3Store_PublishWritesUploadDoc`: stub key `coupa/uploads/<id>.md` equals `Document(it)`.

- [ ] **Step 2: Run** `go test ./internal/review -run S3`. Expect FAIL.

- [ ] **Step 3: Implement `S3Store`.** Persist a `record` struct that embeds `Item` and adds `Text string \`json:"text"\``, since `Item.Text` is `json:"-"`. Map `types.NoSuchKey` to `ErrNotFound`. `List` pages through `ListObjectsV2` with Prefix `review/<team>/` and does a GetObject per key. Mark it `// ponytail: one GetObject per item; fine for a demo queue, add an index object if it grows past a few hundred`. `List` returns items without Text (the UI never needs it), and `Get` returns them with Text. Never cache state between calls.

- [ ] **Step 4: Run** `go test ./internal/review`. Expect PASS.

- [ ] **Step 5: Commit.** Subject: "Keep the KB review queue in S3 so it survives restarts".

---

### Task 3: Admin and uploader endpoints, wiring

**Files:**
- Modify: `services/chat-api/internal/handler/admin.go`, `admin_test.go`
- Modify: `services/chat-api/internal/handler/upload.go`, `upload_test.go` (add `Mine`)
- Modify: `services/chat-api/internal/config/config.go`, `config_test.go`
- Modify: `services/chat-api/cmd/server/main.go`

**Interfaces:**
- Consumes: `Store` (Task 1), `NewS3Store`/`Publish` (Task 2), `UploadPageID`, `Body`.
- Produces (HTTP):
  - `GET  /v1/admin/pending` returns pending items only (unchanged shape).
  - `GET  /v1/admin/pending/{id}/text` returns `text/plain` of `review.Body(it)`. 404 if the item is missing or in another team.
  - `POST /v1/admin/pending/{id}/approve` returns 200. 404 for another team or a missing item, 409 if not pending, 502 if indexing or publishing fails (the item stays pending), 503 with no indexer.
  - `POST /v1/admin/pending/{id}/reject`, with optional body `{"reason": "..."}`, returns 200. 400 if the reason is over 500 characters, then 404 or 409 as for approve.
  - `GET  /v1/uploads/mine` (any authed user) returns up to 20 of the caller's items in the team, newest first: `[{id, filename, status, reason, createdAt, decidedAt}]`.
- `AdminHandler` gains `Publish func(ctx context.Context, it review.Item) error`. If it is nil, publishing is skipped (memory mode).
- `UploadHandler` gains a method `Mine(w, r)`.
- `config.Config` gains `ReviewBucket string` from `KA_REVIEW_BUCKET`.

- [ ] **Step 1: Write failing tests** in `admin_test.go`, using the existing `withScope` helper style plus a `stubStore` (or the real `review.NewMemoryStore()`):
  - `TestAdmin_Approve_OtherTeam404`: item in `star`, caller scoped to `coupa`, gets 404, and `Publish` is not called.
  - `TestAdmin_Approve_NotPending409`: reject first, then approve, gets 409.
  - `TestAdmin_Reject_StoresReason`: body `{"reason":"duplicate of X"}`, then `Get` shows the reason.
  - `TestAdmin_Reject_ReasonTooLong400`.
  - `TestAdmin_Text_ReturnsBody`: content type `text/plain`, and the body equals `review.Body(it)`.
  - `TestUpload_Mine_FiltersByUploader`: items from `dev@example.com` and `other@example.com`. The caller gets only their own, in the JSON shape above.
  - Approve's success and publish-failure paths need a real `*index.Indexer`. Test them with an `httptest` OpenSearch stub that accepts `_bulk`, and a stub embedder: `TestAdmin_Approve_PublishFails502StaysPending`, and `TestAdmin_Approve_PublishesAfterIndex`, which asserts that `Publish` got the item and the status is Approved.

- [ ] **Step 2: Run** `go test ./services/chat-api/internal/handler`. Expect FAIL.

- [ ] **Step 3: Implement the handlers.** Approve indexes `ingest.Page{Team, SpaceKey: "UPLOAD", PageID: review.UploadPageID(it.ID), Title: it.Filename, URL: "upload://"+id+"/"+filename, Markdown: review.Body(it)}`. Then it calls `Publish` if set, then `SetStatus(..., Approved, "")`. Map `ErrNotFound` to 404 and `ErrNotPending` to 409 in `status404or500`. Do the 409 check (the `Get` result is not Pending) before indexing.

- [ ] **Step 4: Wire `main.go`.** If `cfg.ReviewBucket != ""`, call `awsx.S3`. On error, exit 1 with "review: set AWS_REGION/credentials or unset KA_REVIEW_BUCKET". Then use `store := review.NewS3Store(client, bucket)`, set `adminH.Publish = store.Publish`, and log "review queue: s3". Otherwise use `review.NewMemoryStore()` and `log.Warn("review queue in memory; pending uploads are lost on restart and approved uploads on reseed; set KA_REVIEW_BUCKET")`. Register `/v1/admin/pending/{id}/text` on `adminAuthed`, and `/v1/uploads/mine` on `authed`. Add `KA_REVIEW_BUCKET` to `config.go` and to a config test.

- [ ] **Step 5: Run** `go test ./...`, `go vet ./...` and `make lint`. Expect PASS.

- [ ] **Step 6: Commit.** Subject: "Persist approved uploads to S3 and let uploaders see review status".

---

### Task 4: Infra: IAM, manifest, local bucket, docs

**Files:**
- Modify: `terraform/foundation/iam.tf` (`aws_iam_role_policy.chat_api`)
- Modify: `terraform/foundation/tests/foundation.tftest.hcl`
- Modify: `deploy/k8s/base/chat-api.yaml`, `deploy/k8s/tests/render_test.sh`
- Modify: `Makefile`, `.env.example`, `CLAUDE.md`

- [ ] **Step 1: Write the failing terraform test.** In `chat_api_invokes_only_configured_models_and_reads_its_secret`, replace the `!strcontains(..., "s3:")` assertion with a new run, `chat_api_s3_limited_to_review_and_uploads`. It should assert, by Sid:
  - `ReviewQueue`: Action `["s3:GetObject", "s3:PutObject"]` on `"${module.docs_bucket.arn}/review/*"`.
  - `PublishUploads`: Action `"s3:PutObject"` on `"${module.docs_bucket.arn}/*/uploads/*"`.
  - `ListReviewQueue`: `"s3:ListBucket"` on `module.docs_bucket.arn`, with `Condition = { StringLike = { "s3:prefix" = "review/*" } }`.
  - No `s3:DeleteObject` anywhere in the policy.

  Look the statements up by Sid, not by index. Append them after `UsageMetrics` so the existing `Statement[0]` and `Statement[1]` assertions still hold.

- [ ] **Step 2: Run** `make tf-check`. Expect FAIL on the new run.

- [ ] **Step 3: Add the three statements** to `iam.tf`. **Step 4: Run** `make tf-check`. Expect PASS.

- [ ] **Step 5: Wire the manifest and test it.** In `chat-api.yaml`, add `KA_REVIEW_BUCKET` from `configMapKeyRef: { name: ka-config, key: docs_bucket }` (required, not optional, because `docs_bucket` always renders). In `render_test.sh`, add a check that the rendered chat-api env has `KA_REVIEW_BUCKET` sourced from `docs_bucket`. Run `make k8s-check`. Expect PASS.

- [ ] **Step 6: Local bucket and docs.**
  - Add a `review-bucket-local` Makefile target next to `usage-table-local`, which creates `ka-docs-local` in LocalStack if absent.
  - In `.env.example`, add a commented block: `KA_REVIEW_BUCKET=ka-docs-local`, and `AWS_ENDPOINT_URL_S3=http://s3.localhost.localstack.cloud:4566`. That hostname gives virtual-host addressing without path-style config; verify it once against the running LocalStack. Add a one-line note that `make seed` doesn't re-index locally approved uploads.
  - In `CLAUDE.md` Gotchas, add one line: approved uploads live at `s3://<docs-bucket>/<team>/uploads/` and pending ones at `review/<team>/`. `seed-s3` must stay `cp`, never `sync --delete`, or approved uploads are wiped.

- [ ] **Step 7: Verify locally end to end.** Run `make dev-up`, `make review-bucket-local`, set the `.env` block, then `make run-api`. Upload with `persist=true` and restart chat-api. `GET /v1/admin/pending` still lists the item. Approve it, then run `aws --endpoint-url http://localhost:4566 s3 ls s3://ka-docs-local/coupa/uploads/` and check the `.md` is listed. A question about the doc gets an answer with an `upload://` citation.

- [ ] **Step 8: Commit.** Subject: "Grant chat-api scoped S3 access for the KB review queue".

---

### Task 5: UI: preview, reject reason, My submissions

**Files:**
- Modify: `ui/src/api.js`, `ui/src/api.test.js`
- Modify: `ui/src/components/AdminPanel.jsx`, `AdminPanel.test.jsx`
- Modify: `ui/src/components/Sidebar.jsx` (and add a test next to it)

**Interfaces:**
- Consumes: the HTTP endpoints from Task 3.
- Produces in `api.js`:
  - `getPendingText(id, team) -> Promise<string>`
  - `rejectPending(id, team, reason = '')`: sends JSON `{reason}`
  - `listMyUploads(team) -> Promise<Item[]>`

- [ ] **Step 1: Write failing tests.**
  - In `api.test.js`, `rejectPending` posts `{"reason":"dup"}`.
  - `AdminPanel.test.jsx` gets `it('previews an item's text')`: clicking "Preview" shows the text from `getPendingText`. It also gets `it('rejects with a reason')`: clicking "Reject" opens an inline input, and confirming calls `rejectPending(id, team, 'dup')`.
  - The Sidebar test gets `it('lists my submissions with status')`: `listMyUploads` resolves with one approved item and one rejected item with a reason, and shows "approved" and "rejected: dup".

- [ ] **Step 2: Run** `npm --prefix ui test`. Expect FAIL.

- [ ] **Step 3: Implement.**
  - Preview: a toggled `<pre>` under the row, `max-h-64 overflow-auto`, with the text fetched on first open.
  - Reject: an inline text input, max length 500, plus Confirm and Cancel buttons.
  - Sidebar: a collapsed-by-default "My submissions" section. Fetch on expand and on team change; each row shows the filename and status, plus the reason when rejected.

- [ ] **Step 4: Run** `npm --prefix ui test`, then `npm --prefix ui run build`. Expect PASS and a clean build.

- [ ] **Step 5: Commit.** Subject: "Show upload previews to reviewers and review status to uploaders".
