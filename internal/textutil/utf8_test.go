package textutil

import (
	"testing"
	"unicode/utf8"
)

func TestProtoString_validUnchanged(t *testing.T) {
	const s = "OHADA — article 1"
	if got := ProtoString(s); got != s {
		t.Fatalf("got %q want %q", got, s)
	}
}

func TestProtoString_replacesInvalidBytes(t *testing.T) {
	invalid := "hello \xff\xfe world"
	got := ProtoString(invalid)
	if !utf8.ValidString(got) {
		t.Fatalf("invalid utf-8: %q", got)
	}
	if got == invalid {
		t.Fatal("expected replacement of invalid bytes")
	}
}

func TestTruncateRunes_doesNotSplitUTF8(t *testing.T) {
	const s = "é" + "é" + "é" // 3 runes, 6 bytes in UTF-8
	got := TruncateRunes(s, 2)
	if utf8.RuneCountInString(got) != 2 {
		t.Fatalf("got %d runes", utf8.RuneCountInString(got))
	}
	if !utf8.ValidString(got) {
		t.Fatalf("invalid utf-8 after truncate: %q", got)
	}
}

func TestSnippetPreview_byteSliceWouldBreakUTF8(t *testing.T) {
	// "é" is 2 bytes; byte slice at 1 would break UTF-8.
	body := "café au lait"
	got := SnippetPreview(body, 4)
	if !utf8.ValidString(got) {
		t.Fatalf("invalid snippet: %q", got)
	}
}
