//go:build !windows

package winsetup

import "os"

func busyFile(error) bool { return false }

func replaceFile(temporary, name string) error { return os.Rename(temporary, name) }

func createFile(temporary, name string) error {
	if err := os.Link(temporary, name); err != nil {
		return err
	}
	return os.Remove(temporary)
}
