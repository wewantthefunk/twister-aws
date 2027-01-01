package twister

import (
	"bytes"
	"testing"
)

func TestReadmeMarkdownEmbedded(t *testing.T) {
	if len(ReadmeMarkdown) == 0 {
		t.Fatal("embedded docs/GUIDE.md is empty")
	}
	if !bytes.HasPrefix(ReadmeMarkdown, []byte("# Twister\n")) {
		t.Fatalf("embedded docs/GUIDE.md does not start with the Twister heading")
	}
}
