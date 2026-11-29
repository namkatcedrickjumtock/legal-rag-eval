// Package chunk builds type-aware RAG units from published library entities.
package chunk

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/namkatcedrickjumtock/legal-rag-eval/internal/richtext"
)

const (
	// defaultMaxRunes targets Kronk embed models with a 512-token input cap
	// (e.g. embeddinggemma-300m). Runes != tokens; stay conservative for FR/legal text.
	defaultMaxRunes = 400
	// defaultOverlap gives consecutive embed chunks shared context at boundaries.
	defaultOverlap  = 80
	MaterialTypeDiv = "division"
	MaterialTypeArt = "article"
)

// Input is one indexable entity before embedding.
type Input struct {
	DocumentID    string
	DocumentRef   string
	DocumentTitle string
	MaterialID    string
	MaterialRef   string
	MaterialTitle string
	MaterialType  string
	JSONBody      string
	LegacyBody    string
}

// Row is one vector-store row candidate (embedding filled by indexer).
type Row struct {
	ID           string
	EntityType   string
	ChunkRole    string
	DocumentID   string
	MaterialID   string
	MaterialType string
	ChunkIndex   int
	SourceRef    string
	Title        string
	Body         string
	ContentHash  string
}

// BuildRows returns chunk rows for a document header or one material.
func BuildRows(in Input, maxRunes, overlap int) ([]Row, error) {
	if maxRunes <= 0 {
		maxRunes = defaultMaxRunes
	}
	if overlap <= 0 {
		overlap = defaultOverlap
	}
	if overlap >= maxRunes {
		overlap = maxRunes / 5
	}

	if in.MaterialID == "" {
		body := strings.TrimSpace(in.DocumentTitle + "\n" + in.DocumentRef)
		if body == "" {
			return nil, nil
		}
		body = trimToMaxRunes(body, maxRunes)
		return []Row{makeRow(in.DocumentID, "", "document", "document_header", "", in.DocumentTitle, in.DocumentRef, body, 0)}, nil
	}

	switch strings.ToLower(strings.TrimSpace(in.MaterialType)) {
	case MaterialTypeDiv:
		body := strings.TrimSpace(in.MaterialTitle)
		if body == "" {
			body = strings.TrimSpace(in.MaterialRef)
		}
		if body == "" {
			return nil, nil
		}
		body = trimToMaxRunes(body, maxRunes)
		ref := fmt.Sprintf("%s, %s", in.DocumentTitle, in.MaterialRef)
		return []Row{makeRow(in.DocumentID, in.MaterialID, "material", "division_title", MaterialTypeDiv, in.MaterialTitle, ref, body, 0)}, nil
	case MaterialTypeArt:
		text := strings.TrimSpace(richtext.ExtractRichOrLegacy(in.JSONBody, in.LegacyBody))
		prefix := strings.TrimSpace(in.MaterialRef + "\n" + in.DocumentTitle)
		if text == "" && prefix == "" {
			return nil, nil
		}

		// Split article body with overlap, then prepend citation prefix to each chunk
		// (capped at maxRunes) so embed inputs stay under the model token limit.
		bodyBudget := maxRunes
		if prefix != "" {
			bodyBudget = maxRunes - utf8.RuneCountInString(prefix) - 1
			if bodyBudget < 64 {
				bodyBudget = 64
			}
		}

		var parts []string
		if text == "" {
			parts = []string{""}
		} else {
			parts = splitLongText(text, bodyBudget, overlap)
		}

		ref := fmt.Sprintf("%s, %s", in.DocumentTitle, in.MaterialRef)
		rows := make([]Row, 0, len(parts))
		for i, part := range parts {
			body := part
			if prefix != "" {
				body = strings.TrimSpace(prefix + "\n" + part)
			}
			body = trimToMaxRunes(body, maxRunes)
			rows = append(rows, makeRow(in.DocumentID, in.MaterialID, "material", "article_body", MaterialTypeArt, in.MaterialRef, ref, body, i))
		}
		return rows, nil
	default:
		return nil, nil
	}
}

func makeRow(docID, matID, entityType, role, matType, title, sourceRef, body string, idx int) Row {
	var id string
	if matID != "" {
		id = fmt.Sprintf("%s#chunk_%d", matID, idx)
	} else {
		id = fmt.Sprintf("%s#chunk_0", docID)
	}
	sum := sha256.Sum256([]byte(body))
	return Row{
		ID:           id,
		EntityType:   entityType,
		ChunkRole:    role,
		DocumentID:   docID,
		MaterialID:   matID,
		MaterialType: matType,
		ChunkIndex:   idx,
		SourceRef:    sourceRef,
		Title:        title,
		Body:         body,
		ContentHash:  hex.EncodeToString(sum[:]),
	}
}

// splitLongText splits text into overlapping windows of at most maxRunes runes.
// When overlap > 0, each window after the first reuses the last `overlap` runes
// from the previous window so embeddings retain boundary context.
func splitLongText(text string, maxRunes, overlap int) []string {
	if maxRunes <= 0 {
		return nil
	}
	if utf8.RuneCountInString(text) <= maxRunes {
		return []string{text}
	}
	runes := []rune(text)
	var out []string
	start := 0
	for start < len(runes) {
		end := start + maxRunes
		if end > len(runes) {
			end = len(runes)
		} else {
			window := string(runes[start:end])
			if idx := strings.LastIndex(window, "\n\n"); idx > len(window)/3 {
				paraRunes := utf8.RuneCountInString(window[:idx])
				if paraRunes > 0 {
					end = start + paraRunes
				}
			}
		}
		chunk := strings.TrimSpace(string(runes[start:end]))
		if chunk != "" {
			out = append(out, chunk)
		}
		if end >= len(runes) {
			break
		}
		nextStart := end - overlap
		if nextStart <= start {
			nextStart = end
		}
		start = nextStart
	}
	return out
}

func trimToMaxRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes])
}
