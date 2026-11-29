// Package textutil helpers for safe string handling in gRPC/protobuf responses.
package textutil

import (
	"strings"
	"unicode/utf8"
)

// ProtoString ensures s is valid UTF-8 so protobuf string fields can marshal.
// Invalid sequences (legacy DB bytes, binary noise) are replaced with U+FFFD.
func ProtoString(s string) string {
	if s == "" || utf8.ValidString(s) {
		return s
	}
	return strings.ToValidUTF8(s, "\uFFFD")
}

// TruncateRunes returns at most maxRunes runes from s, never splitting UTF-8.
func TruncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || s == "" {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	return string([]rune(s)[:maxRunes])
}

// SnippetPreview truncates body text for API snippets (runes, valid UTF-8).
func SnippetPreview(body string, maxRunes int) string {
	clean := ProtoString(body)
	if maxRunes <= 0 {
		return clean
	}
	if utf8.RuneCountInString(clean) <= maxRunes {
		return clean
	}
	return TruncateRunes(clean, maxRunes) + "…"
}
