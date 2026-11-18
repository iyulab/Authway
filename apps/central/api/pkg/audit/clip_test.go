package audit

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// What a caller chose — the User-Agent header above all — must fit the column
// that keeps it, or the database refuses the entry and the caller has chosen
// which of their own actions are never recorded.
func TestClipMakesWhatACallerChoseFitItsColumn(t *testing.T) {
	long := strings.Repeat("가", 600)
	got := clip(long, 512)
	if utf8.RuneCountInString(got) != 512 || !utf8.ValidString(got) {
		t.Errorf("a long value became %d characters, valid=%v; want 512 valid", utf8.RuneCountInString(got), utf8.ValidString(got))
	}

	// Bytes that are not UTF-8 are what a database refuses outright.
	if got := clip("curl/8 \xff\xfe agent", 512); !utf8.ValidString(got) || got != "curl/8  agent" {
		t.Errorf("invalid bytes left as %q", got)
	}

	if got := clip("short", 512); got != "short" {
		t.Errorf("a value that fits changed to %q", got)
	}
}
