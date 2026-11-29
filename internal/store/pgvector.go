// Package store persists RAG chunks and runs pgvector similarity search.
package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/namkatcedrickjumtock/legal-rag-eval/internal/config"
	"github.com/pgvector/pgvector-go"
)

// Chunk is one retrievable text unit for rerank and grounded chat.
type Chunk struct {
	ID         string
	SourceRef  string
	Title      string
	Body       string
	Embedding  []float32
	Score      float64
	DocumentID string
	MaterialID string
	ChunkRole  string
	EntityType string
}

// Row is one indexed chunk row (embedding required on upsert).
type Row struct {
	ID                     string
	EntityType             string
	ChunkRole              string
	DocumentID             string
	MaterialID             string
	MaterialType           string
	ChunkIndex             int
	SourceRef              string
	Title                  string
	Body                   string
	ContentHash            string
	Embedding              []float32
	IssueDate              *time.Time
	Tag                    *string
	PublishedCatalogues    json.RawMessage
	PublishedDocumentTypes json.RawMessage
}

// Store wraps a pgx pool against itamba_rag.
type Store struct {
	pool *pgxpool.Pool
}

// Connect opens a pool and applies pending migrations when RagDB.MigrationsPath is set.
func Connect(ctx context.Context, db config.RagDB) (*Store, error) {
	if db.MigrationsPath != "" {
		if err := Migrate(db.DSN(), db.MigrationsPath, db.Name); err != nil {
			return nil, fmt.Errorf("migrate rag db: %w", err)
		}
	}
	pool, err := pgxpool.New(ctx, db.DSN())
	if err != nil {
		return nil, fmt.Errorf("pgx connect: %w", err)
	}
	return &Store{pool: pool}, nil
}

// Close releases the pool.
func (s *Store) Close() {
	s.pool.Close()
}

// UpsertRow inserts or replaces one chunks row.
func (s *Store) UpsertRow(ctx context.Context, row Row) error {
	catalogues := row.PublishedCatalogues
	if len(catalogues) == 0 {
		catalogues = []byte("[]")
	}
	docTypes := row.PublishedDocumentTypes
	if len(docTypes) == 0 {
		docTypes = []byte("{}")
	}

	var matID *uuid.UUID
	if row.MaterialID != "" {
		parsed, err := uuid.Parse(row.MaterialID)
		if err != nil {
			return fmt.Errorf("material id: %w", err)
		}
		matID = &parsed
	}
	docID, err := uuid.Parse(row.DocumentID)
	if err != nil {
		return fmt.Errorf("document id: %w", err)
	}

	_, err = s.pool.Exec(ctx, `
		INSERT INTO chunks (
			id, entity_type, chunk_role, document_id, material_id, material_type,
			chunk_index, source_ref, title, body, content_hash, embedding,
			issue_date, tag, published_catalogues, published_document_types,
			updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12,
			$13, $14, $15::jsonb, $16::jsonb, NOW()
		)
		ON CONFLICT (id) DO UPDATE SET
			entity_type = EXCLUDED.entity_type,
			chunk_role = EXCLUDED.chunk_role,
			document_id = EXCLUDED.document_id,
			material_id = EXCLUDED.material_id,
			material_type = EXCLUDED.material_type,
			chunk_index = EXCLUDED.chunk_index,
			source_ref = EXCLUDED.source_ref,
			title = EXCLUDED.title,
			body = EXCLUDED.body,
			content_hash = EXCLUDED.content_hash,
			embedding = EXCLUDED.embedding,
			issue_date = EXCLUDED.issue_date,
			tag = EXCLUDED.tag,
			published_catalogues = EXCLUDED.published_catalogues,
			published_document_types = EXCLUDED.published_document_types,
			updated_at = NOW()
	`, row.ID, row.EntityType, row.ChunkRole, docID, matID, nullIfEmpty(row.MaterialType),
		row.ChunkIndex, row.SourceRef, row.Title, row.Body, row.ContentHash,
		pgvector.NewVector(row.Embedding), row.IssueDate, row.Tag,
		string(catalogues), string(docTypes))
	if err != nil {
		return fmt.Errorf("upsert %s: %w", row.ID, err)
	}
	return nil
}

// DeleteByDocumentID removes all chunks and collection memberships for a document.
func (s *Store) DeleteByDocumentID(ctx context.Context, documentID uuid.UUID) error {
	return s.DeleteDocument(ctx, documentID)
}

// IsEventProcessed reports indexer idempotency state for an outbox event.
func (s *Store) IsEventProcessed(ctx context.Context, eventID uuid.UUID) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM processed_events WHERE event_id = $1)`, eventID,
	).Scan(&exists)
	return exists, err
}

// MarkEventProcessed records successful indexing for an outbox event.
func (s *Store) MarkEventProcessed(ctx context.Context, eventID uuid.UUID) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO processed_events (event_id) VALUES ($1) ON CONFLICT DO NOTHING`, eventID)
	return err
}

// SearchCosine returns top-k chunks ordered by cosine distance with optional filters.
func (s *Store) SearchCosine(ctx context.Context, query []float32, topK int, filters RetrieveFilters) ([]Chunk, error) {
	if topK <= 0 {
		topK = 5
	}
	filterSQL, filterArgs, _ := buildFilterClause(filters, 3)
	args := []any{pgvector.NewVector(query), topK}
	args = append(args, filterArgs...)

	var q strings.Builder
	q.WriteString(`
		SELECT id, source_ref, title, body, 1 - (embedding <=> $1) AS score,
		       document_id::text, COALESCE(material_id::text, ''), chunk_role, entity_type
		FROM chunks
		WHERE true`)
	q.WriteString(filterSQL)
	q.WriteString(`
		ORDER BY embedding <=> $1
		LIMIT $2`)

	rows, err := s.pool.Query(ctx, q.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("vector search: %w", err)
	}
	defer rows.Close()

	var out []Chunk
	for rows.Next() {
		var c Chunk
		if err := rows.Scan(
			&c.ID, &c.SourceRef, &c.Title, &c.Body, &c.Score,
			&c.DocumentID, &c.MaterialID, &c.ChunkRole, &c.EntityType,
		); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Count returns the number of stored chunks.
func (s *Store) Count(ctx context.Context) (int64, error) {
	var n int64
	err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM chunks`).Scan(&n)
	return n, err
}

// Ping verifies database connectivity.
func Ping(ctx context.Context, databaseURL string) error {
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	return conn.Ping(ctx)
}

func nullIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
