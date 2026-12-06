# Ingestion & Retrieval — how it actually works

A plain-language reference (with the real technical terms) for the two pipelines
in this project, so you don't have to re-read the code each time. File paths are
given so you can check the source directly.

**One-liner:** markdown extraction → heading-based, line-preserving, overlapping
chunking → heading-augmented **dense (bi-encoder) embeddings** → **team-scoped
kNN index**; at query time → gates → query rewrite → **filtered kNN search** →
**LLM re-ranker** → relevance floor → grounded, cited generation over SSE.

---

## Ingestion (loading documents into the knowledge base)

Runs offline / on a controlled refresh. Code: `internal/extract`, `internal/chunker`,
`internal/embed`, `internal/ingest`, `internal/index`.

### 1. Extract → markdown (text only)
Source documents are converted to markdown. Images and diagrams are **dropped at
extract time** — the index is text only.
- *Technical:* HTML→markdown conversion (`internal/chunker/html2md.go`), extractors in `internal/extract`.

### 2. Chunk by heading, then pack into overlapping windows
We don't cut documents into fixed-size blocks. Instead:
- Split the doc into **sections by top-level markdown headings**.
- Pack each section into windows of **~800 words** (a token approximation),
  **breaking only at line boundaries** — so a 20-bullet list is never flattened
  into one run-on paragraph (line structure is treated as content).
- Carry **~100 words of overlap** between consecutive windows, so a bullet cut by
  a window boundary still appears whole in one window.
- *Technical:* `chunker.Split(md, targetTokens=800, overlap=100)` → `packLines`
  (`internal/chunker/chunker.go`; params set in `internal/ingest/ingest.go`).
  This is **structure-aware / recursive-style chunking with overlap**, not
  fixed-size or semantic-boundary splitting.

### 3. Heading-augmented embedding text
The text we embed is **page title + section heading + body**, even though only the
clean body is stored for display and the prompt. Reason: a section called
"Operations" under a page titled "AVR SOAP Service" otherwise contains neither
"AVR" nor "SOAP" — the exact words people search with — so it would rank far too
low. Prepending the heading puts those keywords back into the vector.
- *Technical:* `chunker.EmbedText(pageTitle, sectionPath, body)` (`internal/chunker/embedtext.go`).
  Only the *embedded* text changes; stored chunk text stays the clean body.

### 4. Embed with one bi-encoder model
Each chunk's embed-text is turned into a dense vector by a single embedding model.
- *Technical:* bi-encoder embeddings; `nomic-embed-text` (768-dim) locally,
  Titan Text Embeddings v2 on Bedrock. Built via `embed.New(embed.OptionsFromEnv())`.
  **Hard rule:** indexed vectors and query vectors must come from the *same* model
  (the mock embedder is never a fallback).

### 5. Index into a team-scoped kNN vector store
Vectors are stored in OpenSearch as a `knn_vector` field with cosine similarity,
alongside a required `team` field. The document id is a **hash of the chunk text**
(scoped by team), so re-indexing the same content is idempotent and de-duplicated.
- *Technical:* `knn_vector`, `space_type: cosinesimil` (`internal/index/ensure.go`);
  `docID(team, pageID, section, text)` hash (`internal/ingest/ingest.go`).
- *Guardrail:* `EnsureIndex` refuses an index that lacks a `team` field or whose
  vector width differs (i.e. the embedding model changed). The fix is a deliberate
  delete + reseed — it never auto-recreates.

> **When you must reseed:** any change to the chunker or `EmbedText` changes the
> chunk-text hashes, so run `make seed` (it drops the index first) or stale chunks
> rank against fresh ones.

---

## Retrieval (answering a question)

Runs per question. Code: `internal/rag/orchestrator.go` (+ `rewrite`, `rerank`,
`opensearch` client). The orchestrator applies gates first, then the retrieval
pipeline.

### Gates (checked before any search)
In order (`Orchestrator.Answer`):
1. **Ticket create** — a confirm-before-write ServiceNow conversation.
2. **Greeting gate** — "hi / thanks / how are you?" get a warm reply and **no
   retrieval**. Retrieval scores can't tell small talk from a real question on
   this embedder, so we gate on the message text itself. Fail-safe: anything not
   clearly small talk falls through to retrieval (`internal/rag/greeting.go`).
3. **Ticket count / ticket lookup** — date-scoped counts and ticket-intent
   questions route to live ServiceNow instead of the knowledge base.

### The retrieval pipeline
1. **Query rewrite** — the user's question (plus history) is rewritten into a
   better *search* query. The rewritten query is used only for retrieval; the
   model still answers the question the user actually asked.
   - *Technical:* `internal/rewrite` (LLM-based query rewriting), via `o.queries(...)`.
2. **Dense retrieval (filtered kNN)** — the query is embedded with the same model
   and matched by **k-nearest-neighbour vector search over cosine similarity**.
   The **team filter lives *inside* the kNN clause** (not a post-filter), so a
   team only ever sees its own chunks. Pulls a pool of `TopK`.
   - *Technical:* `knn.embedding` with `filter` (`services/chat-api/internal/opensearch/client.go`).
   - *Scoring scale:* `Chunk.Score` is on the `(1+cos)/2` scale, i.e. cosine
     `[-1,1]` mapped to `[0,1]`.
3. **LLM re-ranker** — a model reads the **question and each candidate chunk
   together** and reorders them by whether the chunk holds the *specific facts*
   asked for — the cross-encoder signal a vector search structurally can't have.
   This is where generic material stops outranking the specific answer. The top
   `RerankN` become the context. Hardened against the model dropping / repeating /
   inventing ids.
   - *Technical:* `internal/rerank` (`prompt.go`, `reorder.go`). Cross-encoder-style
     re-ranking over the dense-retrieval candidates.
4. **Relevance floor** — if the best chosen chunks are all below
   `KA_RELEVANCE_FLOOR`, we treat it as "nothing relevant here." Optionally we
   then tell the user whether *another of their teams* could answer — returning a
   count only, leaking no content.
   - *Technical:* `belowFloor(...)`, `Counter.Count(...)`. Floor is **calibrated
     per embedding backend**: `0.81` for local nomic-768; provisional ~`0.70` for
     Titan v2 (recalibrate with `/check-retrieval` when the embedder changes).
5. **Grounded generation + citations** — the LLM answers *only* from the context
   chunks and returns citations; tokens stream to the UI.
   - *Technical:* RAG prompt in `internal/rag/prompt.go`; streamed as
     **Server-Sent Events (SSE)** (`retrieval` → `citation` → token stream → `done`).

---

## What we deliberately did **not** use
- **Hybrid retrieval (dense + BM25 lexical / RRF):** evaluated, but the LLM
  re-ranker fixed the failing cases (e.g. the "near-twin" set), so hybrid was
  judged unnecessary for this corpus and not added. See `internal/rag/types.go`
  and `internal/eval`.
- **Image/diagram content in the index:** dropped at extract time; the pipeline is
  text-only today.

## Invariants worth remembering
- **Same embedding model on both sides** — index and query vectors must match, or
  scores are meaningless.
- **Team is required and never inferred** — on every indexed doc and every request
  (`X-Team` header). See `docs/superpowers/specs/2026-08-30-team-segregation-design.md`.
- **Relevance floor is per-backend** — recalibrate it (and re-verify the greeting
  gate) whenever the embedder changes.
- **Changing the chunker or `EmbedText` ⇒ reseed** (`make seed`), because chunk ids
  hash the chunk text.
