package twister

import (
	"bytes"
	"testing"
)

func TestReadmeMarkdownEmbedded(t *testing.T) {
	if len(ReadmeMarkdown) == 0 {
		t.Fatal("embedded README.md is empty")
	}
	if !bytes.HasPrefix(ReadmeMarkdown, []byte("# Twister\n")) {
		t.Fatalf("embedded README.md does not start with the Twister heading")
	}
}
