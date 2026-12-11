//go:build darwin || linux

package daemon

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestLostOwnerUsesSaveBarrierAndNeverImplicitlyDiscards(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		t.Run(map[bool]string{false: "saved", true: "blocked"}[blocked], func(t *testing.T) {
			c := &Control{record: record{State: State{Boot: "fixture"}}}
			stopped, resumed, reported := false, false, false
			calls := 0
			hooks := Hooks{PrepareStop: func(context.Context, string) error {
				calls++
				if blocked {
					return errors.New("unsaved")
				}
				return nil
			},
				DiscardSaves: func(context.Context, string) error { t.Fatal("discard without authorization"); return nil },
				Resume:       func(context.Context) error { resumed = true; return nil }, Stop: func() { stopped = true }}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			c.watchOwner(ctx, 42, hooks, func(error) { reported = true }, func() bool { return true }, time.Millisecond)
			if calls != 1 || stopped == blocked || resumed != blocked || reported != blocked {
				t.Fatalf("stopped=%v resumed=%v reported=%v calls=%d", stopped, resumed, reported, calls)
			}
		})
	}
}
