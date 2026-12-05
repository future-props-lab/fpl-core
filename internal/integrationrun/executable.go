package integrationrun

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// NewExecutableResolver searches only provider-supplied directories, or an
// explicitly absolute command. It never reads PATH, expands a shell/home
// expression or executes a candidate while preparing a configuration.
func NewExecutableResolver(directories ...string) (ExecutableResolver, error) {
	paths := make([]string, 0, len(directories))
	if len(directories) > 128 {
		return nil, executableUnavailable()
	}
	for _, directory := range directories {
		if !filepath.IsAbs(directory) || strings.ContainsRune(directory, 0) {
			return nil, executableUnavailable()
		}
		directory = filepath.Clean(directory)
		if !slices.Contains(paths, directory) {
			paths = append(paths, directory)
		}
	}
	return func(ctx context.Context, command string) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if command == "" || len(command) > 4096 || strings.ContainsRune(command, 0) {
			return "", executableUnavailable()
		}
		candidates := []string{command}
		if !filepath.IsAbs(command) {
			if filepath.Base(command) != command || command == "." || command == ".." {
				return "", executableUnavailable()
			}
			candidates = make([]string, 0, len(paths))
			for _, directory := range paths {
				candidates = append(candidates, filepath.Join(directory, command))
			}
		}
		for _, candidate := range candidates {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			real, err := filepath.EvalSymlinks(candidate)
			if err != nil || !filepath.IsAbs(real) {
				continue
			}
			info, err := os.Stat(real)
			if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
				if err = ctx.Err(); err != nil {
					return "", err
				}
				return real, nil
			}
		}
		return "", executableUnavailable()
	}, nil
}

func executableUnavailable() error {
	return fault.New(503, "mcp_runtime_unavailable", "MCP 可执行文件不可用；请核对提供方部署")
}
