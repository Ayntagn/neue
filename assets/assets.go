// Package assets holds the brand artwork the app draws itself: the
// original neue geometric vector mark.
package assets

import _ "embed"

// Profile is the application's vector mark, an SVG of filled paths.
//
//go:embed brand.svg
var Profile []byte
