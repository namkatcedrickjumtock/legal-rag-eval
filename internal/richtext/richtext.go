// Package richtext flattens TipTap/ProseMirror JSON (and legacy HTML) to plain
// text for RAG chunking and search indexing. Block-aware separators preserve
// paragraph/table boundaries for better chunk splits on long legal articles.
package richtext

import (
	"encoding/json"
	"html"
	"regexp"
	"strings"
	"unicode"
)

var htmlTagRe = regexp.MustCompile(`(?s)<[^>]*>`)

// ExtractRichOrLegacy prefers JSON-flattened text; falls back to stripped HTML.
func ExtractRichOrLegacy(jsonRaw, legacyHTML string) string {
	if txt := FlattenJSON(jsonRaw); txt != "" {
		return txt
	}
	return StripHTML(legacyHTML)
}

// FlattenJSON walks ProseMirror JSON and emits plain text with block separators.
func FlattenJSON(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return raw
	}
	var b strings.Builder
	walk(v, &b, false)
	return compactSpaces(b.String())
}

func walk(n any, b *strings.Builder, inTableCell bool) {
	switch t := n.(type) {
	case map[string]any:
		typ, _ := t["type"].(string)
		switch normalizeType(typ) {
		case "text":
			if s, ok := t["text"].(string); ok && s != "" {
				b.WriteString(s)
			}
		case "hard_break", "hardBreak":
			b.WriteByte('\n')
		case "image":
			if attrs, ok := t["attrs"].(map[string]any); ok {
				if alt, ok := attrs["alt"].(string); ok && alt != "" {
					b.WriteString(alt)
				}
			}
		case "table_cell", "tableCell", "table_header", "tableHeader":
			for _, vv := range t {
				walk(vv, b, true)
			}
			b.WriteByte('\t')
		case "table_row", "tableRow":
			for _, vv := range t {
				walk(vv, b, inTableCell)
			}
			b.WriteByte('\n')
		case "paragraph", "heading", "blockquote", "list_item", "listItem",
			"bullet_list", "bulletList", "ordered_list", "orderedList",
			"code_block", "codeBlock", "doc", "table":
			for _, vv := range t {
				walk(vv, b, inTableCell)
			}
			if !inTableCell && typ != "doc" {
				b.WriteByte('\n')
			}
		default:
			for _, vv := range t {
				walk(vv, b, inTableCell)
			}
		}
	case []any:
		for _, vv := range t {
			walk(vv, b, inTableCell)
		}
	}
}

func normalizeType(typ string) string {
	switch typ {
	case "bullet_list":
		return "bulletList"
	case "ordered_list":
		return "orderedList"
	case "list_item":
		return "listItem"
	case "hard_break":
		return "hardBreak"
	case "code_block":
		return "codeBlock"
	case "table_row":
		return "tableRow"
	case "table_cell":
		return "tableCell"
	case "table_header":
		return "tableHeader"
	default:
		return typ
	}
}

// StripHTML removes tags and decodes entities from legacy HTML bodies.
func StripHTML(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	stripped := htmlTagRe.ReplaceAllString(raw, " ")
	return compactSpaces(html.UnescapeString(stripped))
}

func compactSpaces(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var out strings.Builder
	out.Grow(len(s))
	space := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !space {
				out.WriteByte(' ')
				space = true
			}
			continue
		}
		space = false
		out.WriteRune(r)
	}
	return out.String()
}
