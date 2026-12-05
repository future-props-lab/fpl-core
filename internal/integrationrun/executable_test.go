package integrationrun

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExecutableResolverUsesOnlyExplicitSearchPathsWithoutRunning(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	trusted, ambient := filepath.Join(root, "trusted"), filepath.Join(root, "ambient")
	for _, directory := range []string{trusted, ambient} {
		if err = os.Mkdir(directory, 0700); err != nil {
			t.Fatal(err)
		}
	}
	flag := filepath.Join(root, "must-not-exist")
	for _, directory := range []string{trusted, ambient} {
		if err = os.WriteFile(filepath.Join(directory, "synthetic-mcp"), []byte("#!/bin/sh\ntouch '"+flag+"'\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", ambient)
	resolver, err := NewExecutableResolver(trusted, trusted)
	if err != nil {
		t.Fatal(err)
	}
	path, err := resolver(context.Background(), "synthetic-mcp")
	if err != nil || path != filepath.Join(trusted, "synthetic-mcp") {
		t.Fatal(path, err)
	}
	if _, err = os.Stat(flag); !os.IsNotExist(err) {
		t.Fatal("resolution executed a command", err)
	}
	absoluteOnly, err := NewExecutableResolver()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = absoluteOnly(context.Background(), "synthetic-mcp"); err == nil {
		t.Fatal("ambient PATH was used")
	}
	if path, err = absoluteOnly(context.Background(), filepath.Join(trusted, "synthetic-mcp")); err != nil || path == "" {
		t.Fatal(path, err)
	}
	if err = os.Symlink(filepath.Join(trusted, "synthetic-mcp"), filepath.Join(trusted, "linked")); err != nil {
		t.Fatal(err)
	}
	if path, err = resolver(context.Background(), "linked"); err != nil || path != filepath.Join(trusted, "synthetic-mcp") {
		t.Fatal(path, err)
	}
	for _, command := range []string{"../ambient/synthetic-mcp", "./synthetic-mcp", "~/synthetic-mcp", "", "private-missing-command"} {
		if _, err = resolver(context.Background(), command); err == nil || strings.Contains(err.Error(), command) && command != "" {
			t.Fatal("invalid command accepted or private path exposed", err)
		}
	}
	if _, err = NewExecutableResolver("relative"); err == nil {
		t.Fatal("relative search directory accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = resolver(ctx, "synthetic-mcp"); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled resolution continued", err)
	}
}
