package discord_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"noraegaori/internal/discord"
)

func TestTruncateToLimit(t *testing.T) {
	if got := discord.TruncateToLimit("hello", 10); got != "hello" {
		t.Errorf("short string changed: %q", got)
	}
	got := discord.TruncateToLimit("abcdefghij", 5)
	if len(got) > 5 {
		t.Errorf("result %q exceeds limit 5", got)
	}
	if strings.HasSuffix(got, "...") == false {
		t.Errorf("truncated result should end with ..., got %q", got)
	}

	multibyte := strings.Repeat("가", 20)
	tr := discord.TruncateToLimit(multibyte, 10)
	if len(tr) > 10 {
		t.Errorf("multibyte result %q exceeds limit", tr)
	}
	if utf8.ValidString(tr) == false {
		t.Errorf("truncation split a rune: %q", tr)
	}
}

func TestSplitLinesIntoChunks(t *testing.T) {
	lines := []string{"aaa", "bbb", "ccc", "ddd"}
	chunks := discord.SplitLinesIntoChunks(lines, 8)
	if len(chunks) == 0 {
		t.Fatal("expected at least one chunk")
	}
	for _, c := range chunks {
		if len(c) > 8 {
			t.Errorf("chunk %q exceeds limit 8", c)
		}
	}

	joined := strings.ReplaceAll(strings.Join(chunks, "\n"), "\n", "")
	if joined != "aaabbbcccddd" {
		t.Errorf("chunks lost/reordered content: %q", joined)
	}
}
