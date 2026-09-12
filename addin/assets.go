// Package addinassets exposes the production Vite build to the Go host.
package addinassets

import "errors"

var ErrNotEmbedded = errors.New("production Add-in assets are not embedded")
