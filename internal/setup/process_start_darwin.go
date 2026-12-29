package setup

import (
	"time"

	"golang.org/x/sys/unix"
)

func processStart(processID int) (time.Time, error) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", processID)
	if err != nil {
		return time.Time{}, err
	}
	return time.Unix(info.Proc.P_starttime.Unix()), nil
}
