package host

import (
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

var ErrInvalidAssets = errors.New("invalid Add-in assets")

func newAssetHandler(assets fs.FS) (http.Handler, error) {
	if assets == nil {
		return nil, ErrInvalidAssets
	}
	entry, err := fs.Stat(assets, "taskpane.html")
	if err != nil || !entry.Mode().IsRegular() {
		return nil, ErrInvalidAssets
	}
	files := http.FileServer(http.FS(assets))
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet && request.Method != http.MethodHead {
			response.Header().Set("Allow", "GET, HEAD")
			http.Error(response, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if request.URL.Path == "/" || strings.HasSuffix(request.URL.Path, "/") || path.Clean(request.URL.Path) != request.URL.Path {
			http.NotFound(response, request)
			return
		}
		name := strings.TrimPrefix(request.URL.Path, "/")
		if !fs.ValidPath(name) {
			http.NotFound(response, request)
			return
		}
		info, err := fs.Stat(assets, name)
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(response, request)
			return
		}
		response.Header().Set("X-Content-Type-Options", "nosniff")
		if name == "taskpane.html" {
			response.Header().Set("Cache-Control", "no-store")
		}
		files.ServeHTTP(response, request)
	}), nil
}
