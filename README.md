# legal-rag-eval

A small Go proof of concept and measurement harness for **retrieval-augmented search over a bilingual (English/French) legal library**, built to answer one question: *when an AI search fails, which stage failed: coverage, retrieval or generation?*

> **Status: proof of concept, never deployed.** Every number in `docs/metrics/` is from an exploratory run (n = 10–12 questions, one machine, CPU-only). Nothing here is a production result or an accuracy claim. Read the caveats in `docs/metrics/2026-11-28-poc-vs-legacy-metrics.md` before quoting anything.

## What is in here

| Path | What it is |
|---|---|
| `internal/chunk` | Structure-aware chunker (document header, division title, article body; 400-rune window, 80-rune overlap, citation prefix, content hash) |
| `internal/kronk` | Small OpenAI-compatible HTTP client (embeddings, rerank, chat) for a self-hosted [Kronk](https://github.com/ardanlabs/kronk) model server |
| `internal/store` | Postgres + pgvector store: 768-dim vectors, HNSW index, metadata filters pushed into SQL |
| `internal/rag` | Pipeline: embed → vector search → rerank → grounded answer, with per-stage timings |
| `internal/indexer`, `internal/source` | Reference design for an idempotent queue consumer and publish gate (included to read, **not** exercised in the measurements) |
| `internal/richtext` | Flattens TipTap/ProseMirror JSON to text for chunking |
| `cmd/chat` | Interactive REPL against the pipeline |
| `cmd/cfpeval` | Measurement harness: runs a question file through the pipeline, prints per-stage timings and a vector-only baseline (`CFPEVAL_NOGEN=1` skips generation) |
| `cmd/cfpeval2` | Measurement harness: embeds one document in memory, merges it with the index's candidates, reranks. No database writes |
| `db/migrations`, `docker-compose.yml`, `.env.example` | pgvector schema and a local Postgres |
| `docs/metrics` | Write-up, question sets, ground-truth labels, and the SQL that reproduces the legacy keyword search stages |

## What is NOT in here

- **The legal corpus.** It is proprietary. The harnesses expect a source database with `documents` and `materials` tables; adapt `internal/source` and the SQL in `docs/metrics` to your own corpus.
- **The gRPC service and the production indexer command**, which depend on private modules.
- **Raw output files** that contain the names of private parties from published court cases. The write-up keeps the tables and conclusions.

## Running it (sketch)

```bash
docker compose up -d                     # pgvector Postgres on :5433
cp .env.example .env                     # point KRONK_BASE_URL at your model server
go test ./...
# index your corpus into the chunks table (see internal/indexer for the design), then:
go run ./cmd/chat
CFPEVAL_NOGEN=1 go run ./cmd/cfpeval docs/metrics/known-item-queries.json
SOURCE_DSN=postgres://... go run ./cmd/cfpeval2 questions.json <document-uuid>
```

Models used in the measurements: `embeddinggemma-300m` (embedding), `bge-reranker-v2-m3` (rerank), `Qwen3-0.6B` (answer), all quantised and self-hosted.

## Caveats worth repeating

- Questions in the known-item test were written by the author after reading each answer article.
- The legacy search was reproduced from its SQL on a copy of the data, not from the live service; two of its stages (trigram body fallbacks) were not reproduced.
- Dependency versions were re-resolved with `go mod tidy` for this standalone copy and differ slightly from the original prototype.
- The Code Civil text used in some examples is the 1889 code; **no claim is made that its articles are current law.**
- No licence has been chosen yet.
