//go:build !darwin && !linux

package setup

import (
	"context"
	"net"
	"time"
)

func receiveAnchorListener(ctx context.Context, platform Platform, backend StateBackend, expected RuntimeConfig, clock func() time.Time) (net.Listener, bool, error) {
	if expected.TLS.AnchorGeneration != 0 {
		return nil, true, ErrUnsupportedPlatform
	}
	return nil, false, nil
}
