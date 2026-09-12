//go:build !production

package addinassets

import "io/fs"

func Files() (fs.FS, error) {
	return nil, ErrNotEmbedded
}
