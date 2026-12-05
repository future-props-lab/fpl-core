// fpl-migrate-assets is explicit quarantine maintenance, never a service or an
// account/application activation command. It has no default source or target.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/future-props-lab/fpl-core/internal/migrationassets"
	"github.com/future-props-lab/fpl-core/internal/sourceimport"
)

type cliError string

func (e cliError) Error() string { return string(e) }
func fail(code string) error     { return cliError(code) }

type diagnostic struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func safeDiagnostic(err error) diagnostic {
	code := "maintenance_unconfirmed"
	var own cliError
	if errors.As(err, &own) {
		code = string(own)
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		code = "maintenance_cancelled"
	}
	messages := map[string]string{"arguments_invalid": "需要明确的命令及已批准 evidence/目标参数", "evidence_invalid": "批准证据的格式、字段或明确范围无效", "private_file_invalid": "私有证据或维护标识文件不可用", "path_invalid": "路径必须绝对、规范、存在且不经过符号链接", "path_overlap": "来源、临时目录和目标不得重叠", "private_directory_required": "维护目录必须为既有私有0700目录", "target_exists": "目标已存在，禁止收养或覆盖", "target_invalid": "维护目标标识、组件或范围核验失败", "source_invalid": "来源元数据与批准证据不一致", "maintenance_cancelled": "操作已取消；已有事实和原件回执保留", "maintenance_unconfirmed": "维护尚未确认；已有事实和原件回执保留"}
	message := messages[code]
	if message == "" {
		code = "maintenance_unconfirmed"
		message = messages[code]
	}
	return diagnostic{code, message}
}

type output struct {
	Command     string                                `json:"command"`
	OK          bool                                  `json:"ok"`
	Activated   bool                                  `json:"activated"`
	Initialized bool                                  `json:"initialized,omitempty"`
	Upgraded    bool                                  `json:"upgraded,omitempty"`
	Audit       *migrationassets.UnpreparedAudit      `json:"audit,omitempty"`
	Source      *sourceimport.AssetsSourceFingerprint `json:"source,omitempty"`
	Plan        *sourceimport.AssetsPlanSummary       `json:"plan,omitempty"`
	Copy        *migrationassets.Summary              `json:"copy,omitempty"`
	Error       *diagnostic                           `json:"error,omitempty"`
}

func perform(ctx context.Context, args []string) (out output, resultErr error) {
	if len(args) == 0 {
		return out, fail("arguments_invalid")
	}
	command := args[0]
	out.Command = command
	if command != "inspect" && command != "init-target" && command != "copy" && command != "upgrade-target" && command != "audit-unprepared" && command != "resume-unprepared" {
		out.Command = "invalid"
		return out, fail("arguments_invalid")
	}
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	ep := fs.String("evidence", "", "explicit approved evidence")
	target := fs.String("target", "", "explicit private target")
	var requestID string
	if command == "audit-unprepared" || command == "resume-unprepared" {
		fs.StringVar(&requestID, "request-id", "", "explicit original stable request ID")
	}
	if fs.Parse(args[1:]) != nil || fs.NArg() != 0 || *ep == "" || (command != "inspect" && *target == "") || (command == "inspect" && *target != "") || ((command == "audit-unprepared" || command == "resume-unprepared") && requestID == "") {
		return out, fail("arguments_invalid")
	}
	approved, e := readEvidence(ctx, *ep)
	if e != nil {
		return out, e
	}
	if command != "inspect" {
		if e = targetPath(approved, *ep, *target, command == "init-target"); e != nil {
			return out, e
		}
	}
	snapshot, e := sourceimport.ReadAssetsSnapshot(ctx, approved.Read)
	if e != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		return out, fail("source_invalid")
	}
	defer func() {
		if e := snapshot.Close(); e != nil {
			resultErr = errors.Join(resultErr, fail("source_invalid"))
		}
		resultErr = errors.Join(resultErr, ctx.Err())
	}()
	plan, e := sourceimport.PlanAssetsImport(ctx, snapshot, sourceimport.AssetsPlanRequest{OwnerID: approved.Owner})
	if e != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		return out, fail("source_invalid")
	}
	summary := plan.Summary()
	out.Source = &summary.Source
	switch command {
	case "inspect":
		out.Plan = &summary
		return out, nil
	case "init-target":
		e = initializeTarget(ctx, *target, plan)
		if e == nil {
			out.Initialized = true
		}
		return out, e
	case "copy", "upgrade-target", "audit-unprepared", "resume-unprepared":
		components, e := openTargetMode(ctx, *target, summary.Source, command == "upgrade-target")
		if e != nil {
			return out, e
		}
		defer func() { resultErr = errors.Join(resultErr, components.close()) }()
		if command == "upgrade-target" {
			if e = components.check(); e != nil {
				return out, e
			}
			out.Upgraded = true
			return out, nil
		}
		service, e := migrationassets.New(components.archive, components.custody)
		if e != nil {
			return out, e
		}
		var result migrationassets.Result
		switch command {
		case "audit-unprepared":
			var audit migrationassets.UnpreparedAudit
			audit, result, e = service.AuditUnprepared(ctx, plan, approved.Read, approved.Maximum, requestID)
			if e == nil {
				out.Audit = &audit
			}
		case "resume-unprepared":
			result, e = service.ResumeUnprepared(ctx, plan, approved.Read, approved.Maximum, requestID)
		default:
			result, e = service.Run(ctx, plan, approved.Read, approved.Maximum)
		}
		copy := result.Summary()
		out.Copy = &copy
		if check := components.check(); check != nil {
			e = errors.Join(e, check)
		}
		return out, e
	}
	return out, fail("arguments_invalid")
}
func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	out, e := perform(ctx, args)
	out.OK = e == nil
	if e != nil {
		safe := safeDiagnostic(e)
		out.Error = &safe
		json.NewEncoder(stderr).Encode(safe)
	}
	if json.NewEncoder(stdout).Encode(out) != nil {
		return 1
	}
	if e != nil {
		return 1
	}
	return 0
}
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	cancel()
	os.Exit(code)
}
