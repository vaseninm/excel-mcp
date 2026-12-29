//go:build !darwin && !linux

package setup

import (
	"context"
	"net"
	"time"
)

func newInitialListenerNative(*EndpointLease, RuntimeConfig, time.Time) (initialListenerNative, error) {
	return nil, ErrUnsupportedPlatform
}

func receiveInitialListenerNative(context.Context, InitialListenerRecord) (net.Listener, func(bool) error, error) {
	return nil, nil, ErrUnsupportedPlatform
}
