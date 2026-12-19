package web

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed index.html asset
var uiFS embed.FS

// Handler serves the embedded dashboard at site root.
func Handler() http.Handler {
	sub, err := fs.Sub(uiFS, ".")
	if err != nil {
		panic(err)
	}
	return http.StripPrefix("/", http.FileServer(http.FS(sub)))
}
