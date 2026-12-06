package codeagents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/internal/workspacefiles"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"io"
	"path/filepath"
)

type HistorySnapshot struct {
	root, instance, sha string
	config              Config
	files               []workspacefiles.File
}
type HistoryReceipt struct {
	Version                             int
	State, SnapshotSHA256, ConfigSHA256 string
	Files                               int
}

func (HistorySnapshot) Format(w fmt.State, _ rune) {
	io.WriteString(w, "[private code-agent deployment history]")
}
func (HistorySnapshot) MarshalJSON() ([]byte, error) { return nil, fmt.Errorf("private agent history") }
func historyDigest(v any) string {
	raw, _ := json.Marshal(v)
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}
func ReadHistory(ctx context.Context, coreRoot, instance string) (*HistorySnapshot, error) {
	root := filepath.Join(coreRoot, "agent-runtime")
	config, e := readConfig(root, instance)
	if e != nil {
		return nil, e
	}
	files, e := workspacefiles.Snapshot(ctx, root, "profiles", 10000, 512<<20, 32<<20)
	if e != nil {
		return nil, e
	}
	s := &HistorySnapshot{root: root, instance: instance, config: config, files: files}
	s.sha = historyDigest(struct {
		Config Config
		Files  []workspacefiles.File
	}{config, files})
	return s, nil
}
func (s *HistorySnapshot) Check(ctx context.Context) error {
	current, e := ReadHistory(ctx, filepath.Dir(s.root), s.instance)
	if e != nil || current.sha != s.sha {
		return fmt.Errorf("代码代理来源已变化")
	}
	return ctx.Err()
}

// PreserveHistory retains deployment/login facts as private evidence. It never
// replaces the application's independently edited config or activates a login.
func (s *HistorySnapshot) Preserve(ctx context.Context, destination string) (HistoryReceipt, error) {
	if e := s.Check(ctx); e != nil {
		return HistoryReceipt{}, e
	}
	dir, e := privatefile.OpenDirectory(destination, "profiles", true)
	if e != nil {
		return HistoryReceipt{}, e
	}
	dir.Close()
	raw, _ := json.Marshal(s.config)
	path := filepath.Join(destination, "source-config.json")
	if existing, e := privatefile.Read(path, 128<<10); e == nil {
		if string(existing) != string(raw) {
			return HistoryReceipt{}, fmt.Errorf("代码代理历史目标冲突")
		}
	} else {
		if e = privatefile.Write(path, raw); e != nil {
			return HistoryReceipt{}, e
		}
	}
	if e := workspacefiles.Copy(ctx, s.root, destination, s.files); e != nil {
		return HistoryReceipt{}, e
	}
	if e := s.Check(ctx); e != nil {
		return HistoryReceipt{}, e
	}
	return HistoryReceipt{Version: 1, State: "preserved_not_activated", SnapshotSHA256: s.sha, ConfigSHA256: historyDigest(s.config), Files: len(s.files)}, nil
}
func VerifyHistory(ctx context.Context, destination string, r HistoryReceipt) error {
	raw, e := privatefile.Read(filepath.Join(destination, "source-config.json"), 128<<10)
	if e != nil {
		return e
	}
	var config Config
	if json.Unmarshal(raw, &config) != nil || historyDigest(config) != r.ConfigSHA256 || r.Version != 1 || r.State != "preserved_not_activated" {
		return fmt.Errorf("代码代理历史证明无效")
	}
	files, e := workspacefiles.Snapshot(ctx, destination, "profiles", 10000, 512<<20, 32<<20)
	if e != nil {
		return e
	}
	if len(files) != r.Files || historyDigest(struct {
		Config Config
		Files  []workspacefiles.File
	}{config, files}) != r.SnapshotSHA256 {
		return fmt.Errorf("代码代理历史文件变化")
	}
	return nil
}
