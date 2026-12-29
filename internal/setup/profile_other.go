//go:build !windows

package setup

import (
	"errors"
	"os"
	"syscall"
)

func currentUserProfile() (home, config string, user int, err error) {
	home, homeErr := os.UserHomeDir()
	config, configErr := os.UserConfigDir()
	return home, config, os.Getuid(), errors.Join(homeErr, configErr)
}

func addressInUse(err error) bool { return errors.Is(err, syscall.EADDRINUSE) }
