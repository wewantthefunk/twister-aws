package twister

import _ "embed"

// ReadmeMarkdown is the repository README.md, compiled into the binary so
// /readme and /readme.html work from any working directory and in Docker.
//
//go:embed README.md
var ReadmeMarkdown []byte
