package store

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/namkatcedrickjumtock/legal-rag-eval/internal/source"
)

// ReplaceCollectionMemberships deletes prior rows for a document and inserts fresh ones.
func (s *Store) ReplaceCollectionMemberships(ctx context.Context, documentID uuid.UUID, rows []source.CollectionMembership) error {
	if _, err := s.pool.Exec(ctx,
		`DELETE FROM collection_memberships WHERE document_id = $1`, documentID); err != nil {
		return fmt.Errorf("delete collection memberships: %w", err)
	}
	for _, row := range rows {
		var matID *uuid.UUID
		if row.MaterialID != nil && *row.MaterialID != "" {
			parsed, err := uuid.Parse(*row.MaterialID)
			if err != nil {
				return fmt.Errorf("parse material id: %w", err)
			}
			matID = &parsed
		}
		collID, err := uuid.Parse(row.CollectionID)
		if err != nil {
			return fmt.Errorf("parse collection id: %w", err)
		}
		var ownerID *uuid.UUID
		if row.OwnerUserID != nil && *row.OwnerUserID != "" {
			parsed, err := uuid.Parse(*row.OwnerUserID)
			if err != nil {
				return fmt.Errorf("parse owner user id: %w", err)
			}
			ownerID = &parsed
		}
		if _, err := s.pool.Exec(ctx, `
			INSERT INTO collection_memberships
				(document_id, material_id, collection_id, scope, owner_user_id)
			VALUES ($1, $2, $3, $4, $5)
		`, documentID, matID, collID, row.Scope, ownerID); err != nil {
			return fmt.Errorf("insert collection membership: %w", err)
		}
	}
	return nil
}

// DeleteDocument removes chunks and collection memberships for one document.
func (s *Store) DeleteDocument(ctx context.Context, documentID uuid.UUID) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM chunks WHERE document_id = $1`, documentID); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM collection_memberships WHERE document_id = $1`, documentID)
	return err
}
