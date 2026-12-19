package main

import "embed"

// all: keeps the _-prefixed partials (e.g. settings/_tab_*.html), which a plain
// directory embed skips.
//
//go:embed all:templates
var templatesFS embed.FS

//go:embed static
var staticFS embed.FS

//go:embed RELEASE_NOTES.md
var releaseNotesData []byte
