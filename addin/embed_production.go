//go:build production

package addinassets

import (
	"embed"
	"io/fs"
)

//go:embed dist
var production embed.FS

func Files() (fs.FS, error) {
	return fs.Sub(production, "dist")
}
