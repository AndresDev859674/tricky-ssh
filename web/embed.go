// Package web embeds the browser UI so the Go binary is self-contained.
package web

import _ "embed"

// Page is the complete HTML document served at /.
//
//go:embed index.html
var Page string

// AppJS is the browser application script served at /app.js.
//
//go:embed app.js
var AppJS string
