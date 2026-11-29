// Package indexer consumes documents.updated events and embeds library chunks into itamba_rag.
package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"gorm.io/gorm"

	"github.com/namkatcedrickjumtock/legal-rag-eval/internal/chunk"
	"github.com/namkatcedrickjumtock/legal-rag-eval/internal/kronk"
	"github.com/namkatcedrickjumtock/legal-rag-eval/internal/source"
	"github.com/namkatcedrickjumtock/legal-rag-eval/internal/store"
)

const (
	materialPageSize     = 50
	eventTypeDocsUpdated = "documents.updated"
)

// Indexer mirrors search indexer publish gates but writes only to itamba_rag.
type Indexer struct {
	source     *source.Repository
	store      *store.Store
	kronk      *kronk.Client
	embedModel string
	logger     zerolog.Logger
}

// New constructs a RAG indexer worker.
func New(src *source.Repository, st *store.Store, k *kronk.Client, embedModel string, logger zerolog.Logger) *Indexer {
	return &Indexer{source: src, store: st, kronk: k, embedModel: embedModel, logger: logger}
}

// SearchEvent matches the outbox relay JSON payload.
type SearchEvent struct {
	EventID   string    `json:"event_id"`
	EventType string    `json:"event_type"`
	EntityID  string    `json:"entity_id"`
	Timestamp time.Time `json:"timestamp"`
}

// HandleEvent processes one SQS message.
func (ix *Indexer) HandleEvent(ctx context.Context, evt SearchEvent) error {
	ix.logger.Debug().
		Str("event_id", evt.EventID).
		Str("entity_id", evt.EntityID).
		Str("event_type", evt.EventType).
		Time("event_timestamp", evt.Timestamp).
		Msg("event received from SQS")

	if evt.EventType != eventTypeDocsUpdated {
		ix.logger.Warn().Str("event_type", evt.EventType).Msg("unknown event type; ignoring")
		return nil
	}

	eventUUID, err := uuid.Parse(evt.EventID)
	if err != nil {
		return fmt.Errorf("invalid event_id: %w", err)
	}

	done, err := ix.store.IsEventProcessed(ctx, eventUUID)
	if err != nil {
		return err
	}
	if done {
		ix.logger.Debug().Str("event_id", evt.EventID).Msg("skipping already-processed event")
		return nil
	}

	ix.logger.Info().
		Str("event_id", evt.EventID).
		Str("entity_id", evt.EntityID).
		Str("event_type", evt.EventType).
		Time("event_timestamp", evt.Timestamp).
		Msg("processing document event for RAG indexing")

	if err := ix.indexDocument(ctx, evt.EntityID); err != nil {
		ix.logger.Error().Err(err).
			Str("event_id", evt.EventID).
			Str("entity_id", evt.EntityID).
			Msg("failed to index document for RAG")
		return err
	}

	if err := ix.store.MarkEventProcessed(ctx, eventUUID); err != nil {
		ix.logger.Error().Err(err).
			Str("event_id", evt.EventID).
			Msg("failed to mark event processed")
		return err
	}

	ix.logger.Info().
		Str("event_id", evt.EventID).
		Str("entity_id", evt.EntityID).
		Msg("event processed and embedded successfully")
	return nil
}

func (ix *Indexer) indexDocument(ctx context.Context, entityID string) error {
	doc, err := ix.source.GetDocumentByID(ctx, entityID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			ix.logger.Info().
				Str("document_id", entityID).
				Msg("document not found in source DB; removing from RAG index")
			docID, parseErr := uuid.Parse(entityID)
			if parseErr != nil {
				return fmt.Errorf("parse document id for deletion: %w", parseErr)
			}
			if delErr := ix.store.DeleteDocument(ctx, docID); delErr != nil {
				ix.logger.Error().Err(delErr).Str("document_id", entityID).Msg("failed to delete RAG chunks")
				return delErr
			}
			ix.logger.Info().Str("document_id", entityID).Msg("document removed from RAG index")
			return nil
		}
		ix.logger.Error().Err(err).Str("document_id", entityID).Msg("failed to fetch document from source DB")
		return err
	}

	ix.logger.Info().
		Str("document_id", doc.ID.String()).
		Str("ref", doc.Ref).
		Str("status", doc.Status).
		Msg("handling document for RAG indexing")

	if !canIndexDocument(doc.Status) {
		ix.logger.Info().
			Str("document_id", doc.ID.String()).
			Str("ref", doc.Ref).
			Str("status", doc.Status).
			Msg("document is not client-visible for RAG; removing from RAG index")
		if err := ix.store.DeleteDocument(ctx, doc.ID); err != nil {
			ix.logger.Error().Err(err).Str("document_id", doc.ID.String()).Msg("failed to delete RAG chunks")
			return err
		}
		ix.logger.Info().Str("document_id", doc.ID.String()).Msg("document removed from RAG index")
		return nil
	}

	cataloguesJSON := doc.PublishedCatalogues
	if len(cataloguesJSON) == 0 {
		cataloguesJSON = []byte("[]")
	}
	docTypesJSON := doc.PublishedDocumentTypes
	if len(docTypesJSON) == 0 {
		docTypesJSON = []byte("{}")
	}

	issueDate := doc.IssueDate
	docTag := indexTag(doc.Tag)

	if err := ix.indexChunkInput(ctx, chunk.Input{
		DocumentID:    doc.ID.String(),
		DocumentRef:   doc.Ref,
		DocumentTitle: doc.Title,
	}, cataloguesJSON, docTypesJSON, issueDate, docTag); err != nil {
		return err
	}

	ix.logger.Info().
		Str("document_id", doc.ID.String()).
		Str("ref", doc.Ref).
		Msg("document header embedded")

	offset := 0
	materialCount := 0
	for {
		materials, err := ix.source.GetMaterialsByDocumentID(ctx, doc.ID.String(), offset, materialPageSize)
		if err != nil {
			ix.logger.Error().Err(err).
				Str("document_id", doc.ID.String()).
				Int("offset", offset).
				Msg("failed to fetch material page")
			return err
		}
		if len(materials) == 0 {
			break
		}

		ix.logger.Debug().
			Str("document_id", doc.ID.String()).
			Int("offset", offset).
			Int("page_size", len(materials)).
			Msg("processing material page for RAG indexing")

		for _, mat := range materials {
			if strings.EqualFold(mat.MaterialType, "root") {
				continue
			}
			if !strings.EqualFold(mat.Status, "validated") {
				ix.logger.Debug().
					Str("document_id", doc.ID.String()).
					Str("material_id", mat.ID).
					Str("ref", mat.Ref).
					Str("status", mat.Status).
					Msg("skipping non-validated material")
				continue
			}

			ix.logger.Debug().
				Str("document_id", doc.ID.String()).
				Str("material_id", mat.ID).
				Str("ref", mat.Ref).
				Str("material_type", mat.MaterialType).
				Msg("embedding material chunks")

			matTag := indexMaterialTag(mat.Tag)
			tag := docTag
			if matTag != nil {
				tag = matTag
			}
			if err := ix.indexChunkInput(ctx, chunk.Input{
				DocumentID:    doc.ID.String(),
				DocumentRef:   doc.Ref,
				DocumentTitle: doc.Title,
				MaterialID:    mat.ID,
				MaterialRef:   mat.Ref,
				MaterialTitle: mat.Title,
				MaterialType:  mat.MaterialType,
				JSONBody:      mat.JSONBody,
				LegacyBody:    mat.Body,
			}, cataloguesJSON, docTypesJSON, issueDate, tag); err != nil {
				ix.logger.Error().Err(err).
					Str("document_id", doc.ID.String()).
					Str("material_id", mat.ID).
					Str("ref", mat.Ref).
					Msg("failed to embed material chunks")
				return err
			}
			materialCount++
		}
		offset += materialPageSize
	}

	memberships, err := ix.source.ListCollectionMemberships(ctx, doc.ID.String())
	if err != nil {
		ix.logger.Error().Err(err).
			Str("document_id", doc.ID.String()).
			Msg("failed to list collection memberships")
		return err
	}
	if err := ix.store.ReplaceCollectionMemberships(ctx, doc.ID, memberships); err != nil {
		ix.logger.Error().Err(err).
			Str("document_id", doc.ID.String()).
			Int("membership_count", len(memberships)).
			Msg("failed to replace collection memberships")
		return err
	}

	ix.logger.Info().
		Str("document_id", doc.ID.String()).
		Str("ref", doc.Ref).
		Int("materials_indexed", materialCount).
		Int("collection_memberships", len(memberships)).
		Msg("document fully embedded for RAG")
	return nil
}

func (ix *Indexer) indexChunkInput(ctx context.Context, in chunk.Input, catalogues, docTypes json.RawMessage, issueDate *time.Time, tag *string) error {
	rows, err := chunk.BuildRows(in, 0, 0)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		ix.logger.Debug().
			Str("document_id", in.DocumentID).
			Str("material_id", in.MaterialID).
			Str("material_type", in.MaterialType).
			Msg("no embeddable chunks for input")
		return nil
	}

	ix.logger.Debug().
		Str("document_id", in.DocumentID).
		Str("material_id", in.MaterialID).
		Str("chunk_role", rows[0].ChunkRole).
		Int("chunk_count", len(rows)).
		Str("embed_model", ix.embedModel).
		Msg("embedding chunks via Kronk")

	bodies := make([]string, len(rows))
	for i, r := range rows {
		bodies[i] = r.Body
	}

	t0 := time.Now()
	vecs, err := ix.kronk.Embed(ctx, ix.embedModel, bodies)
	if err != nil {
		return fmt.Errorf("embed: %w", err)
	}
	embedMS := time.Since(t0).Milliseconds()

	for i, r := range rows {
		if err := ix.store.UpsertRow(ctx, store.Row{
			ID:                     r.ID,
			EntityType:             r.EntityType,
			ChunkRole:              r.ChunkRole,
			DocumentID:             r.DocumentID,
			MaterialID:             r.MaterialID,
			MaterialType:           r.MaterialType,
			ChunkIndex:             r.ChunkIndex,
			SourceRef:              r.SourceRef,
			Title:                  r.Title,
			Body:                   r.Body,
			ContentHash:            r.ContentHash,
			Embedding:              vecs[i],
			IssueDate:              issueDate,
			Tag:                    tag,
			PublishedCatalogues:    catalogues,
			PublishedDocumentTypes: docTypes,
		}); err != nil {
			ix.logger.Error().Err(err).
				Str("chunk_id", r.ID).
				Str("document_id", in.DocumentID).
				Str("material_id", in.MaterialID).
				Int("chunk_index", r.ChunkIndex).
				Msg("failed to upsert chunk row")
			return err
		}
	}

	ix.logger.Debug().
		Str("document_id", in.DocumentID).
		Str("material_id", in.MaterialID).
		Int("chunk_count", len(rows)).
		Int64("embed_ms", embedMS).
		Msg("chunks embedded and upserted")
	return nil
}

func indexTag(tag *string) *string {
	if tag == nil {
		return nil
	}
	v := strings.ToLower(strings.TrimSpace(*tag))
	if v == "amended" || v == "repealed" {
		return &v
	}
	return nil
}

// canIndexDocument returns true for client-visible library statuses that should
// stay grounded in RAG (published plus in-flight revisions lawyers can already read).
func canIndexDocument(status string) bool {
	switch status {
	case "published", "revision", "revisionReview":
		return true
	default:
		return false
	}
}

func indexMaterialTag(tag *string) *string {
	return indexTag(tag)
}
