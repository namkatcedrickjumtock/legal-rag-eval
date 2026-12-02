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

## Models used and what each one does

All three models run on a self-hosted [Kronk](https://github.com/ardanlabs/kronk) model server (an OpenAI-compatible HTTP server, default `http://127.0.0.1:11435`, manual at https://www.kronkai.com/manual). All three are 8-bit quantised (Q8_0). Each is chosen with an environment variable, see `.env.example`.

| Role | Model | Variable | What it does in the pipeline | Size on disk |
|---|---|---|---|---|
| Embedding | embeddinggemma-300m (`ggml-org/embeddinggemma-300m-qat-Q8_0`) | `KRONK_EMBED_MODEL` | Turns every chunk, and every question, into a 768-dimension vector for pgvector cosine search. Its input is capped at 512 tokens, which is why chunks are about 400 runes. | 328.6 MB |
| Reranker | bge-reranker-v2-m3 (`gpustack/bge-reranker-v2-m3-Q8_0`) | `KRONK_RERANK_MODEL` | A cross-encoder that rescores the 12 vector-search candidates against the question and keeps the best 5. | 635.7 MB |
| Answer | Qwen3-0.6B (`unsloth/Qwen3-0.6B-Q8_0`) | `KRONK_CHAT_MODEL` | Writes the grounded answer from the 5 passages (temperature 0.2, up to 1,024 tokens). Its prompt says to answer only from the context, cite the source, and say it does not know when the context does not support an answer. | 639.4 MB |

Order at question time is question, embedding model, pgvector search (12 candidates), reranker (top 5), answer model. At index time only the embedding model runs.

The answer model is very small. In the measurements in `docs/metrics` it sometimes gave a wrong or inconsistent verdict even when retrieval had found the right documents, so please do not read this choice as a recommendation for legal answers. Those measurements were run on a CPU-only laptop, so only the proportions between stages carry over, not the timings.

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

The three models and their roles are described in the next section.

## Caveats worth repeating

- Questions in the known-item test were written by the author after reading each answer article.
- The legacy search was reproduced from its SQL on a copy of the data, not from the live service; two of its stages (trigram body fallbacks) were not reproduced.
- Dependency versions were re-resolved with `go mod tidy` for this standalone copy and differ slightly from the original prototype.
- The Code Civil text used in some examples is the 1889 code; **no claim is made that its articles are current law.**
- No licence has been chosen yet.
