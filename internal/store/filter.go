package store

import (
	"encoding/json"
	"fmt"
	"strings"
)

// RetrieveFilters mirrors classic search filters for pgvector retrieval.
type RetrieveFilters struct {
	Tag               string
	DocumentTypeIDs   []string
	CatalogueIDs      []string
	CollectionIDs     []string
	UserCollectionIDs []string
	FilterUserID      string
}

// buildFilterClause appends WHERE fragments for chunks vector search.
func buildFilterClause(f RetrieveFilters, argIdx int) (clause string, args []any, nextIdx int) {
	var parts []string
	idx := argIdx

	if f.Tag != "" {
		parts = append(parts, fmt.Sprintf("tag = $%d", idx))
		args = append(args, f.Tag)
		idx++
	}

	if len(f.DocumentTypeIDs) > 0 {
		ph := make([]string, 0, len(f.DocumentTypeIDs))
		for _, id := range f.DocumentTypeIDs {
			ph = append(ph, fmt.Sprintf("$%d", idx))
			args = append(args, id)
			idx++
		}
		parts = append(parts, fmt.Sprintf("(published_document_types->>'id') IN (%s)", strings.Join(ph, ", ")))
	}

	if len(f.CatalogueIDs) > 0 {
		ors := make([]string, 0, len(f.CatalogueIDs))
		for _, id := range f.CatalogueIDs {
			payload, err := json.Marshal([]map[string]string{{"id": id}})
			if err != nil {
				continue
			}
			ors = append(ors, fmt.Sprintf("published_catalogues @> $%d::jsonb", idx))
			args = append(args, string(payload))
			idx++
		}
		if len(ors) > 0 {
			parts = append(parts, "("+strings.Join(ors, " OR ")+")")
		}
	}

	if sql, cargs, n := collectionFilterSQL(f.CollectionIDs, f.UserCollectionIDs, f.FilterUserID, idx); sql != "" {
		parts = append(parts, sql)
		args = append(args, cargs...)
		idx = n
	}

	if len(parts) == 0 {
		return "", nil, idx
	}
	return " AND " + strings.Join(parts, " AND "), args, idx
}

func collectionFilterSQL(systemIDs, userIDs []string, viewerUserID string, startIdx int) (string, []any, int) {
	if len(systemIDs) == 0 && len(userIDs) == 0 {
		return "", nil, startIdx
	}
	idx := startIdx
	var parts []string
	var args []any

	if len(systemIDs) > 0 {
		ph := make([]string, 0, len(systemIDs))
		for _, id := range systemIDs {
			ph = append(ph, fmt.Sprintf("$%d", idx))
			args = append(args, id)
			idx++
		}
		parts = append(parts, fmt.Sprintf(`EXISTS (
			SELECT 1 FROM collection_memberships cm
			WHERE cm.document_id = chunks.document_id
			  AND cm.scope = 'system'
			  AND cm.collection_id::text IN (%s)
		)`, strings.Join(ph, ", ")))
	}

	if len(userIDs) > 0 && viewerUserID != "" {
		ph := make([]string, 0, len(userIDs))
		for _, id := range userIDs {
			ph = append(ph, fmt.Sprintf("$%d", idx))
			args = append(args, id)
			idx++
		}
		args = append(args, viewerUserID)
		viewerPh := fmt.Sprintf("$%d", idx)
		idx++
		parts = append(parts, fmt.Sprintf(`EXISTS (
			SELECT 1 FROM collection_memberships cm
			WHERE cm.document_id = chunks.document_id
			  AND cm.scope = 'user'
			  AND cm.owner_user_id = %s
			  AND cm.collection_id::text IN (%s)
		)`, viewerPh, strings.Join(ph, ", ")))
	}

	if len(parts) == 0 {
		return "", nil, startIdx
	}
	return "(" + strings.Join(parts, " OR ") + ")", args, idx
}
