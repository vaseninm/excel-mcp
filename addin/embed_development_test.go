//go:build !production

package addinassets

import (
	"errors"
	"testing"
)

func TestDevelopmentBuildDoesNotRequireGeneratedDist(t *testing.T) {
	if files, err := Files(); files != nil || !errors.Is(err, ErrNotEmbedded) {
		t.Fatalf("Files = (%v, %v), want not embedded", files, err)
	}
}
