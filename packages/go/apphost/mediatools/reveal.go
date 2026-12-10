package mediatools

import (
	"context"
	"runtime"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
)

// RevealFolder opens an already scoped local folder without invoking a shell.
// Providers authenticate a local browser session and resolve the owned path.
func RevealFolder(ctx context.Context, path string) error {
	if runtime.GOOS != "darwin" {
		return fault.New(503, "folder_open_unavailable", "本机文件管理器连接不可用")
	}
	if _, err := privatefile.CheckRoot(path); err != nil {
		return fault.New(409, "project_folder_missing", "项目文件夹不存在")
	}
	_, err := process.Run(ctx, process.Options{Executable: "/usr/bin/open", Args: []string{path}, Timeout: 12 * time.Second})
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fault.New(503, "folder_open_unavailable", "本机文件管理器连接不可用")
	}
	return nil
}
