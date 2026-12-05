package process

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestProcessHelper(t *testing.T) {
	if os.Getenv("FPL_PROCESS_HELPER") != "1" {
		return
	}
	switch os.Getenv("FPL_PROCESS_ACTION") {
	case "env":
		fmt.Print(os.Getenv("FPL_PROCESS_PRIVATE"))
		os.Exit(0)
	case "large":
		fmt.Print(strings.Repeat("x", 1<<20))
		os.Exit(0)
	case "wait":
		time.Sleep(10 * time.Second)
		os.Exit(0)
	}
	os.Exit(1)
}
func TestBoundedOutputAndCancellation(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	options := Options{Executable: executable, Args: []string{"-test.run=^TestProcessHelper$"}, Env: []string{"FPL_PROCESS_HELPER=1", "FPL_PROCESS_ACTION=large"}, MaxStdout: 4096}
	if result, err := Run(context.Background(), options); !errors.Is(err, ErrOutputLimit) || len(result.Output) > 4096 {
		t.Fatal("unbounded tool output", err)
	}
	options.Env = []string{"FPL_PROCESS_HELPER=1", "FPL_PROCESS_ACTION=wait"}
	options.Timeout = 100 * time.Millisecond
	started := time.Now()
	if _, err := Run(context.Background(), options); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("tool timeout did not cancel", err)
	}
	if time.Since(started) > 3*time.Second {
		t.Fatal("cancelled tool did not exit promptly")
	}
	options.Executable = "relative-tool"
	if _, err := Run(context.Background(), options); err == nil {
		t.Fatal("relative executable accepted")
	}
}
func TestAmbientCredentialsAreNotInherited(t *testing.T) {
	executable, _ := os.Executable()
	t.Setenv("FPL_PROCESS_PRIVATE", "synthetic-private-value")
	result, err := Run(context.Background(), Options{Executable: executable, Args: []string{"-test.run=^TestProcessHelper$"}, Env: []string{"FPL_PROCESS_HELPER=1", "FPL_PROCESS_ACTION=env"}, MaxStdout: 4096})
	if err != nil || len(result.Output) != 0 {
		t.Fatal("ambient credential inherited", err)
	}
}
