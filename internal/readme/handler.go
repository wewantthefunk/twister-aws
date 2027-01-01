package readme

import (
	"net/http"
)

const htmlPagePrefix = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Twister README</title>
<style>
body { margin: 0; background: #f6f8fa; color: #1f2328; font: 16px/1.55 "Segoe UI", system-ui, sans-serif; }
main { max-width: 920px; margin: 0 auto; padding: 32px 20px 64px; background: #fff; }
h1, h2, h3, h4 { line-height: 1.25; }
h1 { font-size: 2rem; border-bottom: 1px solid #d0d7de; padding-bottom: 0.3em; }
h2 { font-size: 1.5rem; border-bottom: 1px solid #d0d7de; padding-bottom: 0.3em; margin-top: 1.6em; }
h3 { font-size: 1.2rem; margin-top: 1.4em; }
a { color: #0969da; }
code { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 0.9em; background: #f6f8fa; padding: 0.15em 0.35em; border-radius: 4px; }
pre { background: #f6f8fa; padding: 12px 14px; overflow: auto; border-radius: 6px; }
pre code { background: none; padding: 0; }
table { border-collapse: collapse; width: 100%; margin: 1em 0; display: block; overflow: auto; }
th, td { border: 1px solid #d0d7de; padding: 6px 10px; text-align: left; vertical-align: top; }
th { background: #f6f8fa; }
hr { border: 0; border-top: 1px solid #d0d7de; margin: 1.5em 0; }
.meta { color: #656d76; font-size: 0.9rem; }
</style>
</head>
<body>
<main>
<p class="meta">Plain text: <a href="/readme">/readme</a></p>
`

const htmlPageSuffix = `</main>
</body>
</html>
`

// Plain serves the embedded guide as UTF-8 plain text on GET or HEAD /readme.
func Plain(md []byte) http.HandlerFunc {
	return serve(md, "text/plain; charset=utf-8", func(md []byte) []byte {
		return md
	})
}

// HTML serves the embedded guide rendered as HTML on GET or HEAD /readme.html.
func HTML(md []byte) http.HandlerFunc {
	return serve(md, "text/html; charset=utf-8", func(md []byte) []byte {
		body := MarkdownToHTML(string(md))
		return []byte(htmlPagePrefix + body + htmlPageSuffix)
	})
}

func serve(md []byte, contentType string, render func([]byte) []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if len(md) == 0 {
			http.Error(w, "readme not available", http.StatusInternalServerError)
			return
		}
		body := render(md)
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(body)
		}
	}
}
