# M3 SQLite/FTS5 验证与实施报告

状态：验证通过，带 scope 的版本已通过 PR #26 合并到 `main`，随后已由 [单用户全局历史检索方案](./single-user-global-history.md) 的全局 v2 实现替换；迁移手册见 [Task logs 迁移手册](../migrations/migrate-task-logs-to-global-history.md)。

固定依赖：`modernc.org/sqlite v1.64.0`。没有引入 SQLite 专用 build tag；仓库没有 GoReleaser 配置，Dockerfile、release/CI workflow 和直接 `go build` 都使用相同的 `CGO_ENABLED=0` 普通 Go 构建流程。

## 验证环境

- Go `go1.27.3 darwin/arm64`
- Darwin `25.5.0` / macOS `26.5`
- 交叉编译目标：`linux/amd64`、`linux/arm64`、本机 `darwin/arm64`

## SQLite 与静态构建门禁

先在临时模块中固定候选版本，本仓库当时未修改：

```bash
go mod init m3gate
go get modernc.org/sqlite@v1.64.0
CGO_ENABLED=0 go run .
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o gate-linux-amd64 .
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o gate-linux-arm64 .
```

最小程序实际执行了以下路径，而不只是检查编译选项：

- `pragma compile_options` 中存在 `ENABLE_FTS5`；
- 创建 `using fts5(..., tokenize='trigram')` 虚表；
- 插入中英文内容并执行 `MATCH`，命中 `项目进度`；
- 创建并查询独立的 bigram 表，命中 `咖啡`。

结果：

- 普通 `go build` 不需要额外 tag 或环境分支。
- `CGO_ENABLED=0` 的 Linux amd64 与 arm64 产物均为 `statically linked` ELF；本机目标为 arm64 Mach-O。
- 最小验证程序 Linux amd64 产物为 10,279,439 字节。
- `modernc.org/sqlite`、`modernc.org/libc/memory/mathutil` 与 `bigfft` 为 BSD-3-Clause；新增的 `go-humanize`、`go-isatty`、`go-strftime` 为 MIT，与本仓库的 AGPLv3 发布方式兼容。

最终功能分支相对 `main` 的同参数 Linux amd64 构建：

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o /tmp/m3 ./cmd/botler
```

| 产物 | 字节 |
|---|---:|
| `main` | 89,480,166 |
| M3 分支 | 96,327,444 |
| 增量 | 6,847,278（6.53 MiB） |

增量低于 12 MiB 目标，不触发额外发布成本取舍。

## 首次打开与资源

使用独立进程导入 100 条任务日志后关闭连接，再计时执行一次 `Open` 和一次 100 行候选查询。结果为当前开发机器的观测值，不构成所有设备保证：

| 指标 | 结果 |
|---|---:|
| 首次 `Open` | 1.563 ms |
| 100 行查询 | 1.806 ms |
| 合计 | 3.369 ms（目标 ≤ 200 ms） |
| 测试进程最大 RSS | 31,555,584 字节 |
| Go heap alloc（GC 后） | 1,385,544 字节 |

## 查询分派门禁

语料由仓库内的 opt-in 测试生成，包含连续汉字、繁简、中英混合、标点、重复词、大小写、路径和代码符号。运行命令：

```bash
HISTORY_GATE_CORPUS_ROWS=100000 \
  go test ./internal/history -run TestSearchGateCorpus -count=1 -v -timeout=10m

HISTORY_GATE_CORPUS_ROWS=1000000 \
  go test ./internal/history -run TestSearchGateCorpus -count=1 -v -timeout=30m
```

每个查询执行 50 次并检查三个固定种子命中；纯中文路径由单元测试在删除全部 FTS 行后仍能命中，证明三字及以上中文没有切到 trigram。

100,000 行：

| 查询路径 | p95 |
|---|---:|
| 单汉字 `查`（unigram） | 43.07 ms |
| 双汉字 `咖啡`（bigram） | 0.67 ms |
| 双汉字 `香蕉`（bigram） | 32.62 ms |
| 四汉字 `项目进度`（bigram） | 26.36 ms |
| `docker volume`（trigram） | 5.03 ms |
| `C++`（trigram） | 10.39 ms |
| `C+`（10,000 候选有界 LIKE） | 1.40 ms |

数据库 93,876,224 字节，bigram 326,834 行，unigram 610,985 行。

1,000,000 行：

| 查询路径 | p95 |
|---|---:|
| 单汉字 `查`（unigram，目标 ≤ 500 ms） | 39.63 ms |
| 双汉字 `咖啡`（bigram，目标 ≤ 250 ms） | 0.68 ms |
| 双汉字 `香蕉`（bigram，目标 ≤ 250 ms） | 32.15 ms |
| 四汉字 `项目进度`（bigram，目标 ≤ 250 ms） | 26.67 ms |
| `docker volume`（trigram，目标 ≤ 250 ms） | 7.92 ms |
| `C++`（trigram，目标 ≤ 250 ms） | 13.02 ms |
| `C+`（10,000 候选有界 LIKE，目标 ≤ 500 ms） | 1.51 ms |

数据库 947,953,664 字节，bigram 3,268,577 行，unigram 6,109,742 行。辅助索引和 trigram 的磁盘成本明显高于原始短消息；默认 `HISTORY_MAX_DB_BYTES=536870912` 会在达到上限时停止新增索引并报告水位，不会截断已有正文。

## 已实现的协议要点

- SQLite 与 FTS5 是派生副本，位于 `BOTLER_CONFIG_DIR/memory/history.sqlite`；归档、任务日志与 M2 文件仍是来源。
- 安装级随机范围密钥保存在权限 `0600` 的 `history-scope.key`；数据库只保存 HMAC 派生的 `scope_id`，不保存渠道会话 key、principal 或原始记忆 namespace key。
- M3 只写入 private/group 会话历史与 `imported_anonymous` 记录；project-shared 与 scheduler automation 没有可信写入协议，因此不建立恒空的读取分支。
- 中文连续两字及以上只查 bigram，单汉字查 unigram，非 CJK 三字及以上查 trigram，短片段先按时间/项目/作用域限定到最多 10,000 条候选后再做转义 `LIKE`。
- 所有 FTS 用户输入都经过引用并作为绑定参数传入；最终仍以原文 `INSTR`/Go 字面复核。
- 检索排序固定使用最近时间优先，不使用可把低相关结果补进预算的模糊扩展；测试覆盖时间排序，并确认所有 bigram 条件成立但连续原文不成立的伪命中会被过滤。
- 游标由服务端签名并绑定动作、查询、项目、时间范围和允许作用域；模型参数不能提供 SQL、数据库路径或原始 scope key。
- 渠道 `history` 工具不执行同步全量索引，后台按 `HISTORY_INDEX_INTERVAL` 增量维护；新归档最多延迟一个周期可见，结果始终带 `index_lag_ms`。索引错误只降级当前 access 对应的会话或匿名导入作用域，不会因为其他会话出错而屏蔽全部用户。
- 旧任务日志导入只生成 `imported_anonymous` 记录，要求配置 `TASK_LOG_RETENTION`，支持 dry-run、幂等、坏行计数、不可读文件整批停止、源指纹变化后停止并等待显式重导，以及源缺失/到期后的先隐藏再删除。
- 归档保留期、容量清理、`forget` 和显式删除使用共享 `DeletionIntent`；搜索在 SQL 前后都排除未确认意图，数据库正文、bigram/unigram 与 FTS 在同一事务删除。
- `botler history delete --session` 同时清理会话归档源；`--project` 清理该项目的归档与导入派生记录；`--anonymous` 删除派生记录和导入追踪。原始任务日志保留为独立来源。
- `<history-context>` 默认关闭，只在项目确定后的执行阶段使用剩余记忆预算注入，最多 3 条；它不参与路由，也不会写回 M2 或摘要。回复剥离和 TaskLog 注入脱敏均有测试。
- 数据库损坏、密钥缺失、未知 schema 或索引不可用时，搜索 fail-closed，正常任务回复和 M2 `memory list/read` 不受影响；重建保留范围密钥。

## 校验结果

以下命令均通过：

```bash
gofmt -l .
go vet ./...
go test ./...
go test -race ./...
make cover-check
```

`make cover-check` 当前总量为 80.4%（基线 79.7%），`internal/logs` 为 87.8%（基线 88.6%、允许 -2.0 个百分点）。

普通 SQLite `DELETE`、WAL、删除前备份、操作系统快照和已经发送给模型服务的内容仍可能保留旧字节；命令和文档不得把它描述为物理介质上的永久擦除。
