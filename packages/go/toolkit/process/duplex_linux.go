//go:build linux

package process

import (
	"syscall"

	"golang.org/x/sys/unix"
)

func signalDuplexGroup(pid int, signal syscall.Signal) error { return syscall.Kill(-pid, signal) }

func watchDuplexLeader(pid int) *duplexLeader {
	done := &duplexLeader{done: make(chan struct{})}
	// Open synchronously: an asynchronous numeric-PID wait could race Close's
	// reap and later observe a different child that reused the leader's PID.
	fd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		done.err = err
		close(done.done)
		return done
	}
	unix.CloseOnExec(fd)
	go func() {
		defer unix.Close(fd)
		var info unix.Siginfo
		err := unix.Waitid(unix.P_PIDFD, fd, &info, unix.WEXITED|unix.WNOWAIT, nil)
		done.err = err
		close(done.done)
	}()
	return done
}
