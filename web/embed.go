package web

import (
	"embed"
	"io/fs"
)

//go:embed all:*
var WebFS embed.FS

// GetSubFS returns sub filesystem rooted at web/
func GetSubFS() fs.FS {
	return WebFS
}
