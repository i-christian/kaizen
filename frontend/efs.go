// Package frontend contains static files for the application.
package frontend

import (
	"embed"
)

//go:embed "assets"
var Files embed.FS
