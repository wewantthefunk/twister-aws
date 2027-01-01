package readme

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMarkdownToHTML_blocks(t *testing.T) {
	md := "# Title\n\nHello **world** and `code`.\n\n- one\n- two\n\n1. first\n2. second\n\n| A | B |\n|---|---|\n| 1 | 2 |\n\n```bash\necho hi\n```\n"
	got := MarkdownToHTML(md)
	for _, want := range []string{
		`<h1 id="title">Title</h1>`,
		`<p>Hello <strong>world</strong> and <code>code</code>.</p>`,
		`<ul>`,
		`<li>one</li>`,
		`<ol>`,
		`<li>first</li>`,
		`<table>`,
		`<th>A</th>`,
		`<td>1</td>`,
		`<pre><code class="language-bash">echo hi</code></pre>`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
}

func TestMarkdownToHTML_escapesHTML(t *testing.T) {
	got := MarkdownToHTML("Use `<host>` and a <script>alert(1)</script> tag.\n")
	if strings.Contains(got, "<script>") {
		t.Fatalf("unescaped script: %s", got)
	}
	if !strings.Contains(got, "&lt;script&gt;") {
		t.Fatalf("expected escaped script, got %s", got)
	}
	if !strings.Contains(got, "<code>&lt;host&gt;</code>") {
		t.Fatalf("expected escaped code, got %s", got)
	}
}

func TestMarkdownToHTML_links(t *testing.T) {
	got := MarkdownToHTML("See the [CreateAccessKey](https://docs.aws.amazon.com/IAM/latest/APIReference/API_CreateAccessKey.html) API.\n")
	want := `<a href="https://docs.aws.amazon.com/IAM/latest/APIReference/API_CreateAccessKey.html">CreateAccessKey</a>`
	if !strings.Contains(got, want) {
		t.Fatalf("missing link in %s", got)
	}
}

func TestMarkdownToHTML_rejectsUnsafeLinks(t *testing.T) {
	got := MarkdownToHTML("[x](javascript:alert(1))\n")
	if strings.Contains(got, "<a ") {
		t.Fatalf("unsafe link rendered: %s", got)
	}
}

func TestMarkdownToHTML_repoGuide(t *testing.T) {
	path := filepath.Join("..", "..", "docs", "GUIDE.md")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := MarkdownToHTML(string(b))
	for _, want := range []string{
		`<h1 id="twister">Twister</h1>`,
		`<h2 id="layout">Layout</h2>`,
		`<table>`,
		`<pre><code class="language-bash">`,
		`href="https://docs.aws.amazon.com/IAM/latest/APIReference/API_CreateAccessKey.html"`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("repo guide HTML missing %q", want)
		}
	}
	if strings.Contains(got, "<script>") {
		t.Fatal("repo guide HTML contained a script tag")
	}
}
