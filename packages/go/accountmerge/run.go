package accountmerge

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"os"
	"time"
)

type Request struct {
	Operation string            `json:"operation"`
	Source    string            `json:"source"`
	Roots     map[string]string `json:"roots"`
}

func Run(ctx context.Context, config string, providers []Provider) error {
	data, e := privatefile.Read(config, 65536)
	if e != nil {
		return e
	}
	var req Request
	if json.Unmarshal(data, &req) != nil || len(req.Operation) < 8 || len(req.Operation) > 100 || (req.Source != "fpl" && req.Source != "local") {
		return errors.New("请提供操作编号、来源及工坊目录")
	}
	jobs, e := acquire(req.Roots, providers)
	if e != nil {
		return e
	}
	defer func() {
		for _, j := range jobs {
			j.close()
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, 60*time.Minute)
	defer cancel()
	source := principal{name: "本机所有者"}
	if req.Source == "fpl" {
		source, e = authorize(ctx, jobs[0].provider, "原")
		if e != nil {
			return e
		}
	}
	target, e := authorize(ctx, jobs[0].provider, "目标")
	if e != nil {
		return e
	}
	if source.subject == target.subject {
		return errors.New("请选择不同账号")
	}
	ctx, cancelOperations := context.WithTimeout(ctx, 60*time.Minute)
	defer cancelOperations()
	fmt.Printf("从 %q 转移到 %q。原账号将失去已转移内容，密钥不迁移。\n", source.name, target.name)
	var ready []*job
	var failed []error
	for _, j := range jobs {
		e = j.prepare(ctx, source, target, req.Operation)
		if e == nil {
			e = verifyPreparedRuntime(ctx, j.stage, j.provider.App, target)
		}
		if e == nil {
			j.after, e = fingerprint(j.stage)
		}
		if e != nil {
			var pathErr *os.PathError
			if errors.As(e, &pathErr) {
				fmt.Printf("%s 预检未通过，检查文件完整性和访问权限，保留原数据。\n", j.provider.App)
			} else {
				fmt.Printf("%s 预检未通过 (%q)，保留原数据。\n", j.provider.App, e.Error())
			}
			failed = append(failed, e)
			continue
		}
		ready = append(ready, j)
		r := j.report
		fmt.Printf("%s：%d 个项目、%d 项素材、%d 段对话、%d 个模型提供方、%d 条任务记录。\n", j.provider.App, r.Projects, r.Files, r.Conversations, r.Providers, r.Tasks)
		for _, name := range r.Renames {
			fmt.Printf("  %q\n", name)
		}
	}
	if len(ready) > 0 {
		fmt.Printf("仅执行以上 %d 项。输入 TRANSFER 确认，其他输入取消。\n", len(ready))
		reader := bufio.NewScanner(os.Stdin)
		if !reader.Scan() || reader.Text() != "TRANSFER" {
			return errors.New("已取消")
		}
		for _, j := range ready {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if e = j.commit(); e != nil {
				failed = append(failed, e)
				fmt.Println(j.provider.App, "未切换")
			}
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("%d 个工坊未完成，请只重试失败项", len(failed))
	}
	return nil
}
