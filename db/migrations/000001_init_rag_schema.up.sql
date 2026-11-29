-- Dedicated RAG vector store (itamba_rag). Classic FTS remains in itamba_search only.

CREATE EXTENSION IF NOT EXISTS vector;

-- Outbox consumer idempotency (event_id from SQS documents.updated payload).
CREATE TABLE processed_events (
    event_id      UUID PRIMARY KEY,
    processed_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_processed_events_processed_at ON processed_events (processed_at);

-- Embedded text chunks for retrieval and metadata filtering.
CREATE TABLE chunks (
    id              TEXT PRIMARY KEY,
    entity_type     TEXT NOT NULL CHECK (entity_type IN ('document', 'material')),
    chunk_role      TEXT NOT NULL CHECK (chunk_role IN (
                        'document_header', 'division_title', 'article_body')),
    document_id     UUID NOT NULL,
    material_id     UUID NULL,
    material_type   TEXT NULL,
    chunk_index     INT NOT NULL DEFAULT 0,
    source_ref      TEXT NOT NULL,
    title           TEXT NOT NULL DEFAULT '',
    body            TEXT NOT NULL,
    content_hash    TEXT NOT NULL DEFAULT '',
    embedding       vector(768) NOT NULL,
    issue_date      DATE NULL,
    tag             TEXT NULL CHECK (tag IS NULL OR tag IN ('amended', 'repealed')),
    published_catalogues     JSONB NOT NULL DEFAULT '[]'::jsonb,
    published_document_types JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_chunks_embedding_hnsw
    ON chunks USING hnsw (embedding vector_cosine_ops)
    WITH (m = 16, ef_construction = 64);

CREATE INDEX idx_chunks_document_id ON chunks (document_id);
CREATE INDEX idx_chunks_material_id ON chunks (material_id) WHERE material_id IS NOT NULL;
CREATE INDEX idx_chunks_entity_type ON chunks (entity_type);
CREATE INDEX idx_chunks_issue_date ON chunks (issue_date);
CREATE INDEX idx_chunks_tag ON chunks (tag) WHERE tag IS NOT NULL;
CREATE INDEX idx_chunks_doc_type ON chunks ((published_document_types->>'id'));
CREATE INDEX idx_chunks_catalogues ON chunks USING GIN (published_catalogues jsonb_path_ops);

-- Denormalized collection membership for vector-search filters (rebuilt on each index).
CREATE TABLE collection_memberships (
    id              BIGSERIAL PRIMARY KEY,
    document_id     UUID NOT NULL,
    material_id     UUID NULL,
    collection_id   UUID NOT NULL,
    scope           TEXT NOT NULL CHECK (scope IN ('system', 'user')),
    owner_user_id   UUID NULL
);

CREATE INDEX idx_collection_memberships_document ON collection_memberships (document_id);
CREATE INDEX idx_collection_memberships_collection ON collection_memberships (collection_id, scope);
CREATE INDEX idx_collection_memberships_user_collection ON collection_memberships (collection_id, owner_user_id)
    WHERE scope = 'user';
