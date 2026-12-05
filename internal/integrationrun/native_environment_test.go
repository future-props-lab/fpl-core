package integrationrun

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/internal/integrations"
	"github.com/future-props-lab/fpl-core/internal/integrations/mcpclient"
)

func TestMCPProviderPATHSupportsEnvShebangWithoutHostEnvironment(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	trusted := filepath.Join(root, "trusted")
	if err = os.Mkdir(trusted, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink("/bin/sh", filepath.Join(trusted, "fpl-controlled-shell")); err != nil {
		t.Fatal(err)
	}
	server := filepath.Join(root, "owned-server")
	script := `#!/usr/bin/env fpl-controlled-shell
if [ -n "${FPL_HOST_SECRET_UNDECLARED-}" ] || [ -n "${HOME-}" ]; then exit 71; fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | /usr/bin/sed -E -n 's/^.*"id":("[^"]*"|[0-9]+)[,}].*$/\1/p')
  [ -n "$id" ] || continue
  case "$line" in
    *'"method":"initialize"'*) printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":"2025-11-25","serverInfo":{"name":"controlled-path","version":"1"},"capabilities":{"tools":{}}}}\n' "$id" ;;
    *'"method":"tools/list"'*) printf '{"jsonrpc":"2.0","id":%s,"result":{"tools":[{"name":"echo","inputSchema":{"type":"object"}}]}}\n' "$id" ;;
    *) printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"synthetic unsupported method"}}\n' "$id" ;;
  esac
done
`
	log := filepath.Join(root, "protocol.log")
	script = strings.Replace(script, "while IFS= read -r line; do", "while IFS= read -r line; do\n  printf '%s\\n' \"$line\" >> "+strconv.Quote(log), 1)
	if err = os.WriteFile(server, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FPL_HOST_SECRET_UNDECLARED", "synthetic-host-only-private")
	t.Setenv("HOME", filepath.Join(root, "not-inherited-home"))
	t.Setenv("PATH", trusted) // ambient PATH must not make the first case succeed
	resolve, err := NewExecutableResolver(trusted)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := integrations.ExecutionSnapshot{Kind: "mcp", MCP: &integrations.McpDefinition{Transport: "stdio", Command: server, TimeoutMS: 3000}}
	r := Request{Operation: "validate", Input: json.RawMessage(`{}`)}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	without, err := (Native{ResolveExecutable: resolve}).Prepare(ctx, snapshot, r)
	if err != nil {
		t.Fatal(err)
	}
	first, err := without.Run(ctx, func(context.Context) error { return nil })
	if err != nil || first.Complete {
		t.Fatal("ambient environment made controlled interpreter available", first, err)
	}
	base := map[string]string{"PATH": trusted}
	prepared, err := (Native{ResolveExecutable: resolve, BaseEnvironment: base}).Prepare(ctx, snapshot, r)
	if err != nil {
		t.Fatal(err)
	}
	base["PATH"] = filepath.Join(root, "not-used-after-prepare")
	observed, err := prepared.Run(ctx, func(context.Context) error { return nil })
	if err != nil || !observed.Complete || observed.Discovery == nil || len(observed.Discovery.Tools) != 1 {
		if data, readErr := os.ReadFile(log); readErr == nil {
			t.Log(string(data))
		}
		t.Fatal("provider PATH shebang failed or host env inherited", observed, err)
	}
}

type environmentCipher struct{}

func (environmentCipher) Decrypt(value string) (string, error) { return value, nil }

type captureEnvironment struct{ values []string }

func (c *captureEnvironment) Invoke(_ context.Context, r mcpclient.Request, _ func(context.Context) error) (mcpclient.Observation, error) {
	c.values = append([]string(nil), r.Configuration.Environment...)
	return mcpclient.Observation{}, nil
}

func TestConfiguredMCPEnvironmentOverridesProviderBaseline(t *testing.T) {
	capture := &captureEnvironment{}
	n := Native{Cipher: environmentCipher{}, MCP: capture, ResolveExecutable: func(context.Context, string) (string, error) { return "/bin/sh", nil }, BaseEnvironment: map[string]string{"PATH": "/provider-only", "BASE": "declared"}}
	snapshot := integrations.ExecutionSnapshot{Kind: "mcp", MCP: &integrations.McpDefinition{Transport: "stdio", Command: "shell", TimeoutMS: 3000}, EnvironmentCiphertext: `{"PATH":"/configured-only","OWNED":"synthetic-private"}`}
	prepared, err := n.Prepare(context.Background(), snapshot, Request{Operation: "validate"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = prepared.Run(context.Background(), func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	want := []string{"BASE=declared", "OWNED=synthetic-private", "PATH=/configured-only"}
	if len(capture.values) != len(want) {
		t.Fatal(capture.values)
	}
	for i, v := range want {
		if capture.values[i] != v {
			t.Fatal(capture.values)
		}
	}
}
