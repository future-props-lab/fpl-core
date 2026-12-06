//go:build darwin || linux

package process

import (
	"context"
	"errors"
	"io"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestDuplexFinalAbsenceRequiresPositiveConfirmation(t *testing.T) {
	for _, c := range []struct {
		term, kill error
		confirmed  bool
	}{
		{nil, nil, true}, {syscall.ESRCH, nil, true}, {syscall.EPERM, syscall.ESRCH, true}, {syscall.EIO, syscall.ESRCH, true},
		{syscall.EPERM, nil, false}, {nil, syscall.EPERM, false}, {syscall.ESRCH, syscall.EPERM, false}, {syscall.EIO, syscall.EIO, false},
	} {
		err := duplexSignalError(c.term, c.kill)
		if (err == nil) != c.confirmed {
			t.Fatalf("TERM=%v KILL=%v result=%v", c.term, c.kill, err)
		}
		if !c.confirmed && !errors.Is(err, ErrDuplexCleanup) {
			t.Fatal("lost unknown-cleanup marker", err)
		}
	}
}
func TestDuplexReapDeadlineNeverDiscardsCompletedWaitEvidence(t *testing.T) {
	deadline := make(chan time.Time)
	close(deadline)
	for i := 0; i < 1000; i++ {
		waited := make(chan error, 1)
		want := errors.New("recorded exit")
		waited <- want
		got, confirmed := awaitDuplexReap(waited, deadline)
		if !confirmed || got != want {
			t.Fatal("discarded completed Wait")
		}
	}
	if _, confirmed := awaitDuplexReap(make(chan error), deadline); confirmed {
		t.Fatal("deadline pretended to reap process")
	}
}
func TestDuplexConcurrentNaturalExitsRetainFinalOutputAndConfirmedReap(t *testing.T) {
	var group sync.WaitGroup
	for i := 0; i < 4; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			for n := 0; n < 25; n++ {
				s := duplexFixture(t, context.Background(), "final")
				s.Stdin().Close()
				body, err := io.ReadAll(s.Stdout())
				if err != nil || string(body) != "final protocol bytes\n" {
					t.Error("final output", string(body), err)
				}
				result, err := s.Wait()
				if err != nil || result.ExitCode != 0 {
					t.Error("natural exit not confirmed", result, err)
				}
				if err = s.Close(); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	group.Wait()
}
