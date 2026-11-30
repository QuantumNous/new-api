//go:build noweb

package main

import "embed"

// API-only build: the frontend build is not embedded, so buildFS is empty
// and indexPage is nil. router.SetRouter detects the nil index page and
// registers a 404 fallback instead of the dashboard routes.

var buildFS embed.FS

var indexPage []byte
