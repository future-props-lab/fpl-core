package sourceimport

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestCustodyInputVisitorCloseRevokesWithoutOpeningOriginals(t *testing.T) {
	request, _, plan, _ := custodySourceFixture(t, []byte("original"), false)
	bound, e := BindCustodyOriginals(context.Background(), plan, request)
	if e != nil {
		t.Fatal(e)
	}
	closed := make(chan error, 1)
	err := bound.VisitCustodyInputs(context.Background(), 1<<20, func(in AssetsCustodyInput) error {
		go func() { closed <- bound.Close() }()
		select {
		case <-bound.state.ctx.Done():
			return context.Canceled
		case <-time.After(time.Second):
			return errors.New("close did not revoke visitor")
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal("closed source visitor succeeded", err)
	}
	select {
	case e = <-closed:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(time.Second):
		t.Fatal("visitor deadlocked close")
	}
}
