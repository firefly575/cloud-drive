package webui

import "embed"

// Files holds the built Vue application (populated by `npm run build`).
//
//go:embed all:dist
var Files embed.FS
