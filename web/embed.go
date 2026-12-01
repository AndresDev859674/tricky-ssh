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

// StyleCSS is the browser stylesheet served at /style.css.
//
//go:embed style.css
var StyleCSS string

// WelcomeHTML is the welcome menu content served by /api/welcome.
//
//go:embed welcome.html
var WelcomeHTML string
