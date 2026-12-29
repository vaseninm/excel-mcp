//go:build !darwin

package setup

import "time"

func processStart(int) (time.Time, error) { return time.Time{}, ErrUnsupportedPlatform }
