package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"
)

// The helper is the test executable itself, so transport tests need no installed Python or model.
func TestEngineProcessHelper(t *testing.T) {
	if os.Getenv("FPL_ENGINE_TEST_HELPER") != "1" {
		return
	}
	count := 0
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		var in struct {
			Value int    `json:"value"`
			Mode  string `json:"mode"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &in); err != nil {
			os.Exit(2)
		}
		count++
		switch in.Mode {
		case "block":
			time.Sleep(10 * time.Second)
		case "invalid":
			fmt.Println("not JSON")
			continue
		case "progress":
			fmt.Println(`{"progress":50}`)
		}
		value, _ := json.Marshal(map[string]int{"value": in.Value, "count": count})
		fmt.Println(string(value))
	}
	os.Exit(0)
}
func fixture(t *testing.T, idle time.Duration) *Process {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p, err := New(Options{Executable: executable, Arguments: []string{"-test.run=^TestEngineProcessHelper$"}, Environment: []string{"FPL_ENGINE_TEST_HELPER=1"}, IdleTimeout: idle})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}
func TestSerialResponsesRemainBoundToRequests(t *testing.T) {
	p := fixture(t, time.Minute)
	var wg sync.WaitGroup
	failures := make(chan error, 20)
	for index := range 20 {
		wg.Add(1)
		go func(value int) {
			defer wg.Done()
			var out struct {
				Value int `json:"value"`
				Count int `json:"count"`
			}
			if err := p.Call(context.Background(), map[string]int{"value": value}, &out); err != nil {
				failures <- err
				return
			}
			if out.Value != value {
				failures <- fmt.Errorf("response from another request")
			}
		}(index)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatal(err)
	}
	var last struct {
		Count int `json:"count"`
	}
	if err := p.Call(context.Background(), map[string]int{"value": 99}, &last); err != nil {
		t.Fatal(err)
	}
	if last.Count != 21 {
		t.Fatal("worker was not reused", last.Count)
	}
}
func TestCancellationDiscardsWorkerWithoutRetry(t *testing.T) {
	p := fixture(t, time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	var output any
	started := time.Now()
	err := p.Call(ctx, map[string]string{"mode": "block"}, &output)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 6*time.Second {
		t.Fatal("cancel did not close owned worker", err)
	}
	var next struct {
		Count int `json:"count"`
	}
	if err := p.Call(context.Background(), map[string]int{"value": 1}, &next); err != nil {
		t.Fatal(err)
	}
	if next.Count != 1 {
		t.Fatal("cancelled process reused or request retried", next.Count)
	}
}
func TestInvalidOutputAndProgressFrames(t *testing.T) {
	p := fixture(t, time.Minute)
	var output any
	if err := p.Call(context.Background(), map[string]string{"mode": "invalid"}, &output); err == nil {
		t.Fatal("invalid engine output accepted")
	}
	frames := 0
	err := p.Exchange(context.Background(), map[string]any{"mode": "progress", "value": 7}, func(data json.RawMessage) (bool, error) {
		frames++
		var out map[string]int
		if err := json.Unmarshal(data, &out); err != nil {
			return false, err
		}
		_, done := out["value"]
		return done, nil
	})
	if err != nil || frames != 2 {
		t.Fatal("progress/result exchange failed", err, frames)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.Call(context.Background(), map[string]int{"value": 1}, &output); err == nil {
		t.Fatal("closed engine restarted")
	}
}
