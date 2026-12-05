//go:build darwin

package process

import (
	"errors"
	"syscall"

	"golang.org/x/sys/unix"
)

func signalDuplexGroup(pid int, signal syscall.Signal) error {
	err := syscall.Kill(-pid, signal)
	if !errors.Is(err, syscall.EPERM) {
		return err
	}
	// XNU killpg filters out zombies but retains the empty group until reap,
	// returning EPERM when no live member was found. Do not ignore EPERM:
	// query only this still-pinned group and require no live members.
	members, probeErr := unix.SysctlKinfoProcSlice("kern.proc.pgrp", pid)
	if probeErr != nil {
		return err
	}
	for _, member := range members {
		if member.Proc.P_stat != 5 {
			return err
		}
	} // SZOMB
	return syscall.ESRCH
}

func watchDuplexLeader(pid int) *duplexLeader {
	done := &duplexLeader{done: make(chan struct{})}
	queue, err := unix.Kqueue()
	if err != nil {
		done.err = err
		close(done.done)
		return done
	}
	unix.CloseOnExec(queue)
	change := unix.Kevent_t{Ident: uint64(pid), Filter: unix.EVFILT_PROC, Flags: unix.EV_ADD | unix.EV_ENABLE | unix.EV_ONESHOT, Fflags: unix.NOTE_EXIT}
	// Register before Close can reap. Kqueue then owns a process reference,
	// rather than looking up this numeric PID after it could be reused.
	_, err = unix.Kevent(queue, []unix.Kevent_t{change}, nil, nil)
	go func() {
		defer unix.Close(queue)
		// A short-lived leader may exit before registration. It is still our
		// unreaped child, so ESRCH is a natural-exit notification, not PID reuse.
		if err == nil {
			events := make([]unix.Kevent_t, 1)
			for {
				_, err = unix.Kevent(queue, nil, events, nil)
				if !errors.Is(err, unix.EINTR) {
					break
				}
			}
		}
		if errors.Is(err, unix.ESRCH) {
			err = nil
		}
		done.err = err
		close(done.done)
	}()
	return done
}
