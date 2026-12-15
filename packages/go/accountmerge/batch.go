package accountmerge

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/future-props-lab/fpl-core/internal/identity"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/lifecycle"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
)

type principal struct{ subject, name string }
type job struct {
	provider         Provider
	root, stage      string
	before, after    string
	lock, stagedLock *lifecycle.Lock
	report           Report
}

func (j *job) close() {
	if j.stagedLock != nil {
		j.stagedLock.Close()
	}
	if j.stage != "" {
		os.RemoveAll(j.stage)
	}
	if j.lock != nil {
		j.lock.Close()
	}
}
func copySnapshot(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == src {
			return nil
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		dest := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.Mkdir(dest, 0700)
		}
		if !d.Type().IsRegular() {
			return errors.New("目录包含链接或设备文件")
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		hash := sha256.New()
		_, err = io.Copy(io.MultiWriter(out, hash), in)
		if err = errors.Join(err, out.Sync(), out.Close()); err != nil {
			return err
		}
		check, err := os.Open(dest)
		if err != nil {
			return err
		}
		defer check.Close()
		got := sha256.New()
		if _, err = io.Copy(got, check); err != nil || string(got.Sum(nil)) != string(hash.Sum(nil)) {
			return errors.New("备份摘要不一致")
		}
		return nil
	})
}

func (j *job) prepare(ctx context.Context, source, target principal, operation string) error {
	p := j.provider
	raw, e := privatefile.Read(filepath.Join(j.root, "go-owner.json"), 4096)
	if e != nil {
		return e
	}
	var owner struct {
		App      string `json:"application_id"`
		Embedded bool   `json:"embedded_core"`
		Instance string `json:"instance"`
	}
	if json.Unmarshal(raw, &owner) != nil || owner.App != p.App || !owner.Embedded || owner.Instance == "" {
		return errors.New("工坊归属不匹配")
	}
	raw, e = privatefile.Read(filepath.Join(j.root, "identity.json"), 64<<10)
	if e != nil {
		return e
	}
	var binding struct {
		ID      string            `json:"id"`
		Aliases map[string]string `json:"owner_aliases"`
	}
	if json.Unmarshal(raw, &binding) != nil || binding.ID != p.App || len(binding.Aliases) != 0 {
		return errors.New("工坊身份不符或存在历史所有者映射，请先核对")
	}
	receipt := fmt.Sprintf("account-transfer-%x.json", sha256.Sum256([]byte(operation)))
	if _, e = os.Lstat(filepath.Join(j.root, receipt)); e == nil {
		return errors.New("该操作已完成，不重复执行")
	} else if !os.IsNotExist(e) {
		return e
	}
	j.stage, e = os.MkdirTemp(filepath.Dir(j.root), ".fpl-account-stage-")
	if e != nil {
		return e
	}
	if j.before, e = fingerprint(j.root); e != nil {
		return e
	}
	if e = copySnapshot(j.root, j.stage); e != nil {
		return e
	}
	if got, err := fingerprint(j.stage); err != nil || got != j.before {
		return errors.New("副本校验未通过")
	}
	j.stagedLock, e = lifecycle.Acquire(j.stage)
	if e != nil {
		return e
	}
	core := filepath.Join(j.stage, "core")
	raw, e = privatefile.Read(filepath.Join(core, "embedded-workspace.json"), 64<<10)
	if e != nil {
		return e
	}
	var w struct {
		Application identity.LocalDesktopApplication `json:"application"`
		Handover    string                           `json:"source_handover_sha256"`
	}
	if json.Unmarshal(raw, &w) != nil || w.Application.Application.ID != p.App || w.Handover != "" {
		return errors.New("迁入历史需先核对，不自动覆盖")
	}
	s, e := identity.Open(ctx, filepath.Join(core, "identity"))
	if e != nil {
		return e
	}
	defer s.Close()
	var from string
	if source.subject != "" {
		from, e = s.LinkedAccount(ctx, issuer, source.subject)
		if e != nil {
			return errors.New("原身份尚未在此工坊绑定")
		}
	} else {
		a, e := s.Account(ctx, w.Application.AccountID)
		if e != nil || a.Username != "local-owner" || a.Legacy {
			return errors.New("本机所有者不匹配")
		}
		v, e := s.LocalDesktopSession(ctx, w.Application, p.App, w.Application.ClientToken, w.Application.Bridge.Token)
		if e != nil {
			return e
		}
		from = v.Account.ID
	}
	if target.subject == "" || target.subject == source.subject {
		return errors.New("需要独立验证目标身份")
	}
	to, e := resolve(ctx, s, core, p.App, target)
	if e != nil {
		return e
	}
	if from == to || filepath.Base(from) != from || filepath.Base(to) != to || len(from) != 36 || len(to) != 36 {
		return errors.New("账号标识冲突")
	}
	if e = j.provider.transfer(ctx, j.stage, from, to, &j.report); e != nil {
		return e
	}
	if e = p.verifyOriginals(ctx, j.stage, to); e != nil {
		return e
	}
	if e = mergeProfiles(ctx, core, from, to, p.App, &j.report); e != nil {
		return e
	}
	for _, id := range []string{from, to} {
		if e = s.RevokeAll(ctx, id); e != nil {
			return e
		}
	}
	return privatefile.JSON(filepath.Join(j.stage, receipt), map[string]any{"backup": filepath.Base(j.stage), "snapshot": j.before, "application": p.App, "at": time.Now().UTC(), "from": from, "to": to, "report": j.report})
}

func acquire(roots map[string]string, providers []Provider) ([]*job, error) {
	var jobs []*job
	selected := map[string]bool{}
	for _, p := range providers {
		if dir, ok := roots[p.Service]; ok {
			if selected[dir] || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
				return nil, errors.New("请选择不同的绝对路径")
			}
			selected[dir] = true
			jobs = append(jobs, &job{provider: p, root: dir})
		}
	}
	if len(jobs) == 0 || len(jobs) != len(roots) {
		return nil, errors.New("工坊列表为空或含未知工坊")
	}
	sort.Slice(jobs, func(i, k int) bool { return jobs[i].root < jobs[k].root })
	for i, j := range jobs {
		if filepath.Dir(j.root) == j.root {
			return nil, errors.New("请选择工坊专用目录")
		}
		for _, prev := range jobs[:i] {
			if strings.HasPrefix(j.root, prev.root+string(filepath.Separator)) {
				return nil, errors.New("数据目录不可嵌套")
			}
		}
	}
	for _, j := range jobs {
		l, e := lifecycle.Acquire(j.root)
		if e != nil {
			for _, k := range jobs {
				k.close()
			}
			return nil, fmt.Errorf("请关闭全部所选工坊并核对 %s 目录", j.provider.App)
		}
		j.lock = l
	}
	return jobs, nil
}

func (j *job) commit() error {
	if j.stage == "" || j.stagedLock == nil || j.lock == nil {
		return errors.New("缺少独占维护锁")
	}
	if e := j.unchanged(); e != nil {
		return e
	}
	if e := exchange(j.stage, j.root); e != nil {
		return e
	}
	// The old directory remains locked and retained next to the live tree.
	backup := j.stage
	j.stage = ""
	fmt.Printf("%s 已完成，保留回滚副本 %s\n", j.provider.Service, filepath.Base(backup))
	return nil
}
