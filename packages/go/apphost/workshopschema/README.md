# 工坊 SQLite 登记与初始化

`workshopschema` 供独立工坊的 `internal/schema` 使用。只处理数据库登记、启动检查和显式初始化，调用方提供冻结的历史和应用迁移。无须启动 Core 服务。

```go
//go:embed legacy.json
var legacy []byte

func Registries() map[string][]sqlite.Migration {
    r := workshopschema.MustRegistries(legacy)
    r["studio"] = append(r["studio"], studioMigrations()...)
    return r
}
```

- `MustRegistries` 每次解码为独立的映射和切片。六个工坊冻结的 Assets 历史包含前 21 条迁移，依次核对编号与 SQL 校验值后，采用共享组件的完整序列。输入应为编译期内嵌的可信基线，缺失、截短或不一致会触发 panic。
- 普通启动调用 `workshopschema.Open(ctx, root, service, Registries())`。调用方关闭返回的数据库。缺库、未登记服务、目录权限不符、历史差异均返回错误。已有库的升级仍走应用的显式停机维护流程。
- 仅在显式初始化时调用 `workshopschema.Initialize(ctx, stage, Registries())`。暂存目录需已存在且仅当前用户可访问。允许已有引导文件，任一目标服务目录已存在时会在建库前拒绝。多个库不共享事务，若建库中途出错，应由调用方丢弃暂存目录。

在 Core 运行 `go test ./packages/go/apphost/workshopschema`，每个工坊另运行 `go test ./internal/schema`，检查真实业务迁移与专属升级。
