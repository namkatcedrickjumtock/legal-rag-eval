// Package source reads published library entities from the main Itamba DB for RAG indexing.
package source

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Document is a published document row with denormalised taxonomy JSON.
type Document struct {
	ID                     uuid.UUID
	Ref                    string
	Title                  string
	Status                 string
	IssueDate              *time.Time
	Tag                    *string
	PublishedCatalogues    json.RawMessage
	PublishedDocumentTypes json.RawMessage
	UpdatedAt              time.Time
}

// Material is one indexable material under a document.
type Material struct {
	ID           string
	Ref          string
	Title        string
	MaterialType string
	DocumentID   string
	Status       string
	Body         string
	JSONBody     string
	Position     int64
	Tag          *string
	UpdatedAt    time.Time
}

// CollectionMembership is one row for collection_memberships filter denormalization.
type CollectionMembership struct {
	DocumentID   string
	MaterialID   *string
	CollectionID string
	Scope        string // "system" | "user"
	OwnerUserID  *string
}

// Repository reads source DB rows for the RAG indexer.
type Repository struct {
	db *gorm.DB
}

// NewRepository constructs a source reader.
func NewRepository(db *gorm.DB) *Repository {
	return &Repository{db: db}
}

// GetDocumentByID loads a document and its taxonomy JSON from the main DB.
func (r *Repository) GetDocumentByID(ctx context.Context, id string) (*Document, error) {
	var doc Document
	result := r.db.WithContext(ctx).Raw(`
		SELECT
			d.id, d.ref, d.title, d.status, d.issue_date, d.tag, d.updated_at,
			MIN(row_to_json(dt.*)::text)::jsonb AS published_document_types,
			COALESCE(
				jsonb_agg(to_jsonb(c.*)) FILTER (WHERE c.id IS NOT NULL),
				'[]'::jsonb
			) AS published_catalogues
		FROM documents d
		LEFT JOIN document_types dt ON dt.id = d.document_type_id
		LEFT JOIN document_catalogue_mappings dcm ON dcm.document_id = d.id
		LEFT JOIN catalogues c ON c.id = dcm.catalogue_id
		WHERE d.id = ?
		GROUP BY d.id, d.ref, d.title, d.status, d.issue_date, d.tag, d.updated_at,
			dt.id
	`, id).Scan(&doc)
	if result.Error != nil {
		return nil, fmt.Errorf("get document by id: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return &doc, nil
}

// GetMaterialsByDocumentID returns non-root materials for chunking.
func (r *Repository) GetMaterialsByDocumentID(ctx context.Context, documentID string, offset, limit int) ([]Material, error) {
	var materials []Material
	if err := r.db.WithContext(ctx).
		Table("materials").
		Select("id, ref, title, material_type, document_id, status, body, json_body, position, tag, updated_at").
		Where("document_id = ? AND material_type != 'root'", documentID).
		Order("position ASC NULLS LAST, id ASC").
		Offset(offset).
		Limit(limit).
		Find(&materials).Error; err != nil {
		return nil, fmt.Errorf("get materials by document id: %w", err)
	}
	return materials, nil
}

// ListCollectionMemberships loads system + user collection rows for filter indexing.
func (r *Repository) ListCollectionMemberships(ctx context.Context, documentID string) ([]CollectionMembership, error) {
	var rows []CollectionMembership
	if err := r.db.WithContext(ctx).Raw(`
		SELECT dcm.document_id::text AS document_id, NULL::text AS material_id,
			dcm.collection_id::text AS collection_id, 'system' AS scope, NULL::text AS owner_user_id
		FROM document_collection_mappings dcm
		WHERE dcm.document_id = ?
		UNION ALL
		SELECT m.document_id::text, mcm.material_id::text,
			mcm.collection_id::text, 'system', NULL
		FROM material_collection_mappings mcm
		JOIN materials m ON m.id = mcm.material_id
		WHERE m.document_id = ?
		UNION ALL
		SELECT uci.document_id::text, NULL,
			uci.user_collection_id::text, 'user', uc.user_id::text
		FROM user_collection_items uci
		JOIN user_collections uc ON uc.id = uci.user_collection_id
		WHERE uci.document_id = ?
		UNION ALL
		SELECT m.document_id::text, uci.material_id::text,
			uci.user_collection_id::text, 'user', uc.user_id::text
		FROM user_collection_items uci
		JOIN user_collections uc ON uc.id = uci.user_collection_id
		JOIN materials m ON m.id = uci.material_id
		WHERE m.document_id = ?
	`, documentID, documentID, documentID, documentID).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("list collection memberships: %w", err)
	}
	return rows, nil
}
