package web

import (
	"embed"
	"io/fs"
)

//go:embed index.html detail.html admin.html login.html static
var WebFS embed.FS

func GetSubFS() fs.FS {
	return WebFS
}
