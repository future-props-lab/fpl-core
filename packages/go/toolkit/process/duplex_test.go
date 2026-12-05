//go:build darwin || linux

package process

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestDuplexHelper(t *testing.T) {
	separator := -1
	for i, arg := range os.Args {
		if arg == "--" {
			separator = i
			break
		}
	}
	if separator < 0 || separator+1 >= len(os.Args) {
		return
	}
	args := os.Args[separator+1:]
	switch args[0] {
	case "echo":
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			fmt.Println(scanner.Text())
		}
	case "final":
		fmt.Print("final protocol bytes\n")
	case "env":
		fmt.Println(os.Getenv("FPL_DUPLEX_PRIVATE"))
	case "block-input":
		signal.Ignore(syscall.SIGTERM)
		fmt.Println("ready")
		time.Sleep(time.Minute)
	case "block-output":
		signal.Ignore(syscall.SIGTERM)
		io.Copy(os.Stdout, strings.NewReader(strings.Repeat("x", 16<<20)))
		time.Sleep(time.Minute)
	case "child":
		signal.Ignore(syscall.SIGTERM)
		os.WriteFile(filepath.Join(args[1], "child.pid"), []byte(strconv.Itoa(os.Getpid())), 0600)
		for i := 0; ; i++ {
			os.WriteFile(filepath.Join(args[1], "heartbeat"), []byte(strconv.Itoa(i)), 0600)
			time.Sleep(10 * time.Millisecond)
		}
	case "parent", "leader-exit":
		executable, _ := os.Executable()
		child := exec.Command(executable, "-test.run=^TestDuplexHelper$", "--", "child", args[1])
		child.Env = []string{"GORACE=atexit_sleep_ms=0"}
		if child.Start() != nil {
			os.Exit(3)
		}
		for i := 0; i < 300; i++ {
			if _, err := os.Stat(filepath.Join(args[1], "heartbeat")); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		fmt.Println("ready")
		if args[0] == "parent" {
			signal.Ignore(syscall.SIGTERM)
			child.Wait()
		}
	default:
		os.Exit(2)
	}
	os.Exit(0)
}

func duplexFixture(t *testing.T, ctx context.Context, mode string, args ...string) *DuplexSession {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	options := DuplexOptions{Executable: executable, Args: append([]string{"-test.run=^TestDuplexHelper$", "--", mode}, args...), Env: []string{"GORACE=atexit_sleep_ms=0"}, GracePeriod: 50 * time.Millisecond}
	session, err := StartDuplex(ctx, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := session.Close(); err != nil {
			t.Error(err)
		}
	})
	return session
}

func TestDuplexProtocolEOFAndFinalOutputSurviveNaturalExit(t *testing.T) {
	session := duplexFixture(t, context.Background(), "echo")
	if _, err := io.WriteString(session.Stdin(), "中文协议\n"); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(session.Stdout())
	if line, err := reader.ReadString('\n'); err != nil || line != "中文协议\n" {
		t.Fatal(line, err)
	}
	session.Stdin().Close()
	if rest, err := io.ReadAll(reader); err != nil || len(rest) != 0 {
		t.Fatal("protocol output lost", string(rest), err)
	}
	if result, err := session.Wait(); err != nil || result.ExitCode != 0 {
		t.Fatal(result, err)
	}
	final := duplexFixture(t, context.Background(), "final")
	if result, err := final.Wait(); err != nil || result.ExitCode != 0 {
		t.Fatal(result, err)
	}
	if body, err := io.ReadAll(final.Stdout()); err != nil || string(body) != "final protocol bytes\n" {
		t.Fatal("final bytes closed before read", string(body), err)
	}
}

func TestDuplexCloseUnblocksWritesAndIsConcurrentIdempotent(t *testing.T) {
	session := duplexFixture(t, context.Background(), "block-input")
	if line, err := bufio.NewReader(session.Stdout()).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatal(line, err)
	}
	written := make(chan error, 1)
	go func() { _, err := io.WriteString(session.Stdin(), strings.Repeat("x", 8<<20)); written <- err }()
	select {
	case <-written:
		t.Fatal("stdin did not apply backpressure")
	case <-time.After(30 * time.Millisecond):
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := session.Close(); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	select {
	case err := <-written:
		if err == nil {
			t.Fatal("blocked writer reported success")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("writer still blocked")
	}
	if result, err := session.Wait(); err == nil || result.ExitCode == 0 {
		t.Fatal("forced exit lost", result, err)
	}
}

func TestDuplexCancellationReclaimsOutputBackpressure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	session := duplexFixture(t, ctx, "block-output")
	one := make([]byte, 1)
	if _, err := io.ReadFull(session.Stdout(), one); err != nil {
		t.Fatal(err)
	}
	cancel()
	done := make(chan error, 1)
	go func() { _, err := session.Wait(); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("output backpressure blocked cancellation")
	}
}

func TestDuplexCancellationLeavesAnotherOwnedGroupRunning(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	first := duplexFixture(t, ctx, "echo")
	second := duplexFixture(t, context.Background(), "echo")
	cancel()
	if _, err := first.Wait(); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := io.WriteString(second.Stdin(), "still running\n"); err != nil {
		t.Fatal("other group was stopped", err)
	}
	if line, err := bufio.NewReader(second.Stdout()).ReadString('\n'); err != nil || line != "still running\n" {
		t.Fatal("other group was stopped", line, err)
	}
	second.Stdin().Close()
	if _, err := second.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestDuplexClosesDescendantsEvenAfterLeaderExits(t *testing.T) {
	for _, mode := range []string{"parent", "leader-exit"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			session := duplexFixture(t, context.Background(), mode, root)
			line, err := bufio.NewReader(session.Stdout()).ReadString('\n')
			if err != nil || line != "ready\n" {
				t.Fatal(line, err)
			}
			if err := session.Close(); err != nil {
				t.Fatal(err)
			}
			pidBytes, err := os.ReadFile(filepath.Join(root, "child.pid"))
			if err != nil {
				t.Fatal(err)
			}
			pid, err := strconv.Atoi(string(pidBytes))
			if err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(3 * time.Second)
			for {
				err := syscall.Kill(pid, 0)
				if errors.Is(err, syscall.ESRCH) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("owned descendant survived cleanup")
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

func TestDuplexEnvironmentIsExplicitAndInvalidStartHasNoProcess(t *testing.T) {
	t.Setenv("FPL_DUPLEX_PRIVATE", "synthetic-private-value")
	executable, _ := os.Executable()
	for _, env := range [][]string{nil, {}, {"GORACE=atexit_sleep_ms=0"}} {
		session, err := StartDuplex(context.Background(), DuplexOptions{Executable: executable, Args: []string{"-test.run=^TestDuplexHelper$", "--", "env"}, Env: env, GracePeriod: 2 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(session.Stdout())
		if err != nil || string(body) != "\n" {
			t.Fatal("ambient credential inherited", err)
		}
		if _, err := session.Wait(); err != nil {
			t.Fatal(err)
		}
		if err := session.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for _, options := range []DuplexOptions{{Executable: "relative"}, {Executable: executable, Dir: "relative"}, {Executable: executable, GracePeriod: 6 * time.Second}, {Executable: "/does-not-exist/synthetic"}} {
		if _, err := StartDuplex(context.Background(), options); err == nil {
			t.Fatal("invalid start accepted")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := StartDuplex(ctx, DuplexOptions{Executable: executable}); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled start accepted", err)
	}
}
