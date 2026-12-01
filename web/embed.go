// Package web embeds the browser UI so the Go binary is self-contained.
package web

import (
	"embed"
	"io/fs"
)

// Page is the complete HTML document served at /.
//
//go:embed index.html
var Page string

// AppJS is the browser application script served at /app.js.
//
//go:embed app.js
var AppJS string

// StyleCSS is the browser stylesheet served at /style.css.
//
//go:embed style.css
var StyleCSS string

// WelcomeHTML is the welcome menu content served by /api/welcome.
//
//go:embed welcome.html
var WelcomeHTML string

// imageFiles holds the artwork embedded with the web UI.
//
//go:embed images
var imageFiles embed.FS

// Images is the embedded image directory served at /images/.
var Images = mustSub(imageFiles, "images")

func mustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return sub
}
