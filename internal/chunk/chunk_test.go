package chunk

import (
	"testing"
	"unicode/utf8"
)

func TestSplitLongText_overlapBetweenChunks(t *testing.T) {
	t.Parallel()
	text := stringsRepeat("word ", 120) // 600 runes
	parts := splitLongText(text, 400, 80)
	if len(parts) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(parts))
	}
	for i, p := range parts {
		if n := utf8.RuneCountInString(p); n > 400 {
			t.Errorf("chunk %d has %d runes, want <= 400", i, n)
		}
	}
	// Consecutive chunks should share overlapping tail/head text.
	tail := parts[0][len(parts[0])-40:]
	head := parts[1][:min(40, len(parts[1]))]
	if !stringsContainsOverlap(tail, head) {
		t.Errorf("expected overlap between chunk 0 tail and chunk 1 head\ntail=%q\nhead=%q", tail, head)
	}
}

func TestBuildRows_articleSplitsWithOverlap(t *testing.T) {
	t.Parallel()
	longBody := stringsRepeat("Article sentence. ", 80)
	rows, err := BuildRows(Input{
		DocumentID:    "doc-1",
		DocumentRef:   "LAW/1",
		DocumentTitle: "Test Act",
		MaterialID:    "mat-1",
		MaterialRef:   "Art. 1",
		MaterialType:  MaterialTypeArt,
		LegacyBody:    longBody,
	}, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) < 2 {
		t.Fatalf("expected split article rows, got %d", len(rows))
	}
	for i, r := range rows {
		if r.ChunkIndex != i {
			t.Errorf("row %d: chunk_index=%d", i, r.ChunkIndex)
		}
		if n := utf8.RuneCountInString(r.Body); n > defaultMaxRunes {
			t.Errorf("row %d: body has %d runes, max %d", i, n, defaultMaxRunes)
		}
	}
}

func stringsRepeat(s string, n int) string {
	out := make([]byte, 0, len(s)*n)
	for i := 0; i < n; i++ {
		out = append(out, s...)
	}
	return string(out)
}

func stringsContainsOverlap(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	for size := min(len(a), len(b)); size > 4; size-- {
		suffix := a[len(a)-size:]
		if len(b) >= size && b[:size] == suffix {
			return true
		}
	}
	return false
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
