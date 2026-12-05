// Package lockset serializes one owned resource without blocking unrelated keys.
package lockset

import (
	"context"
	"sync"
)

type entry struct {
	token      chan struct{}
	references int
}
type Locker struct {
	mu      sync.Mutex
	entries map[string]*entry
}

func (l *Locker) Acquire(ctx context.Context, key string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	l.mu.Lock()
	if l.entries == nil {
		l.entries = map[string]*entry{}
	}
	e := l.entries[key]
	if e == nil {
		e = &entry{token: make(chan struct{}, 1)}
		l.entries[key] = e
	}
	e.references++
	l.mu.Unlock()
	drop := func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		e.references--
		if e.references == 0 {
			delete(l.entries, key)
		}
	}
	select {
	case e.token <- struct{}{}:
		var once sync.Once
		release := func() { once.Do(func() { <-e.token; drop() }) }
		if err := ctx.Err(); err != nil {
			release()
			return nil, err
		}
		return release, nil
	case <-ctx.Done():
		drop()
		return nil, ctx.Err()
	}
}
