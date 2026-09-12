//go:build production

package addinassets

import (
	"io/fs"
	"testing"
)

func TestProductionBuildEmbedsTaskpaneAndReferencedAssets(t *testing.T) {
	files, err := Files()
	if err != nil {
		t.Fatal(err)
	}
	taskpane, err := fs.ReadFile(files, "taskpane.html")
	if err != nil || len(taskpane) == 0 {
		t.Fatalf("embedded taskpane = %d bytes, %v", len(taskpane), err)
	}
	entries, err := fs.ReadDir(files, "assets")
	if err != nil || len(entries) == 0 {
		t.Fatalf("embedded assets = %d entries, %v", len(entries), err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.Size() == 0 {
			t.Fatalf("embedded asset %s = %v", entry.Name(), err)
		}
	}
}
