package twister

import _ "embed"

// ReadmeMarkdown is the full guide, docs/GUIDE.md, compiled into the binary so
// /readme and /readme.html work from any working directory and in Docker.
//
//go:embed docs/GUIDE.md
var ReadmeMarkdown []byte
