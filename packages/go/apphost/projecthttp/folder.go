package projecthttp

import (
	"context"
	"net/http"
	"os"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
)

// ResolveFolder verifies project ownership and returns the existing private
// directory for the supplied owner and project IDs, never a client path.
type ResolveFolder func(context.Context, string, string) (string, error)

// OpenLocalFolder uses the restricted desktop command for a browser session.
func OpenLocalFolder(w http.ResponseWriter, r *http.Request, actor apphost.Principal, resolve ResolveFolder) error {
	return OpenFolder(w, r, actor, resolve, func(ctx context.Context, path string) error {
		_, err := process.Run(ctx, process.Options{Executable: "/usr/bin/open", Args: []string{"--", path}, Env: []string{"PATH=/usr/bin:/bin"}, Timeout: 10 * time.Second, MaxStdout: 4096})
		if err != nil {
			return folderUnavailable()
		}
		return nil
	})
}

func folderUnavailable() error {
	return fault.New(503, "folder_open_unavailable", "本机文件管理器连接不可用")
}

// OpenFolder authorizes a local reveal after the host's route-specific checks.
// A missing native port must never fall back to another command.
func OpenFolder(w http.ResponseWriter, r *http.Request, actor apphost.Principal, resolve ResolveFolder, reveal func(context.Context, string) error) error {
	if actor.Actor.AuthKind != "session" {
		return fault.New(403, "browser_session_required", "打开文件夹必须使用浏览器 Session")
	}
	if !actor.Actor.Local {
		return fault.New(403, "local_access_required", "请从本机网站入口打开文件夹")
	}
	if resolve == nil || reveal == nil {
		return folderUnavailable()
	}
	ctx := r.Context()
	if err := ctx.Err(); err != nil {
		return err
	}
	path, err := resolve(ctx, actor.OwnerID, r.PathValue("project"))
	if err != nil {
		return err
	}
	// Refresh can block. A different private directory at the same path is
	// not the one the provider just authorized.
	before, statErr := os.Lstat(path)
	if err := actor.Refresh(ctx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	checked, err := privatefile.CheckRoot(path)
	if statErr != nil || err != nil || checked != path || !before.IsDir() {
		return fault.New(409, "project_folder_missing", "项目文件夹不存在")
	}
	after, err := os.Lstat(checked)
	if err != nil || !os.SameFile(before, after) {
		return fault.New(409, "project_folder_missing", "项目文件夹不存在")
	}
	if err := reveal(ctx, checked); err != nil {
		return err
	}
	jsonio.Write(w, http.StatusOK, map[string]bool{"opened": true})
	return nil
}
