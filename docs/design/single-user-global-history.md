# 单用户全局历史检索方案

状态：全局检索批次已实现。强删除、摘要撤销和持久排除账本仍按独立批次实施，见
[历史强删除、摘要撤销与持久排除](./history-forget-and-exclusions.md)。

相关文档：

- [M3 历史检索与验证](./memory-phase-m3-history-search.md)
- [历史强删除、摘要撤销与持久排除](./history-forget-and-exclusions.md)
- [Task logs 迁移手册](../migrations/migrate-task-logs-to-global-history.md)

## 目标

botler 按单用户私聊部署，不做多租户，也不支持群聊。目标调用场景只有用户本人的 Telegram/WeChat 私聊、CLI 和 scheduler；不存在群成员、群共享会话或群聊权限分支。

目标行为：

- 所有渠道共用一份历史索引。
- 新产生的会话记录自动进入同一份历史索引。
- 旧 `task-logs` 显式导入同一份历史索引。
- Telegram、WeChat、CLI 都能检索旧日志与新对话；自动召回面向同一私聊用户启用。
- 不再生成或使用 `history-scope.key`。
- M2 长期记忆的数据模型和用途分层保持不变；私聊/CLI 的 personal/project/global 是用途分层，不是多租户隔离。
- 删除群聊相关代码和配置分支，不把“禁用群功能”实现成长期保留的 if 判断；如果渠道仍可能收到非私聊事件，在渠道入口直接拒绝或忽略。

安全边界：

- 显式 `history` 搜索和自动召回都使用全局索引；所有调用者都视为同一个已验证的单用户。
- 这里的“所有调用者”包括通过 Telegram allowlist 或 WeChat owner/extra-sender 校验的每个发送者。历史层不按发送者再分区，因此任何被允许给 bot 发消息的人都可能检索全部历史；若不允许共享，应在渠道 allowlist 层拒绝该发送者。
- 不支持群聊是产品边界，不是运行期配置。群聊专用 scope、只读规则、自动召回例外和测试都应删除，不能以“群聊时禁用”继续保留代码复杂度。
- 渠道适配器若仍能观察到群消息，必须在入口拒绝/忽略，不能把消息传入 dispatch、M2 或 M3。

## 删除而非新增

这是对现有 M3 的减法，不增加跨渠道同步服务：

- 删除渠道、会话、项目的 HMAC `scope_id` 计算和过滤。
- 删除 `history-scope.key`。
- 删除 `imported_anonymous` 访问范围和 `--anonymous` 参数。
- 删除游标中的作用域绑定。
- 删除归档写入中的 `HistoryRef` / `HistoryAccess` 元数据。
- 删除历史工具与自动召回的渠道 scope 判断。
- 不新增第二套数据库或跨渠道复制任务。

项目、时间范围和查询词仍作为检索过滤条件保留；它们属于检索语义，不是访问隔离。

## 与 M2 的边界

M2 的 personal/project/global 用途分层保持不变，但群聊专用的只读/禁写分支随群聊能力一起删除。这是明确的 M2 行为变化：`MEMORY_GROUP_WRITE` 及群聊读写规则会被删除。升级前需要检查现有配置是否包含 `MEMORY_GROUP_WRITE=1`；它不会影响私聊 M2，但升级后不再有作用。全局历史不会成为读取 M2 的旁路：

- `history` 工具只检索 `history.sqlite` 的会话归档和导入日志，不读取 `/memory/store` 或 `/memory/projects`。
- M3 结果不会写入 M2，不会触发审批，也不会扩大 M2 的注入范围。
- 某条事实如果曾出现在原始对话中，其历史原文可能被全局历史搜索命中；这属于原文检索，不等于调用方取得了 M2 global 条目。
- 如果需要 M2 跨渠道共享，继续使用 M2 自己的 owner 别名和作用域规则，不与本方案混用。

## 存储模型

全局历史使用全新的 schema v2。由于带 scope 的版本从未正式使用，不把旧 `history.sqlite` 迁移到新 schema。

`BOTLER_CONFIG_DIR/memory/history.sqlite` 继续是派生副本，来源仍是：

- `conversations-v2/` 中已提交的用户可见会话归档；
- 显式导入的 `task-logs/*.jsonl`。

逻辑记录继续保留来源类型、任务 ID、项目、时间、执行阶段、状态、内容 hash、批次和原文，但去掉：

```text
scope_id
imported_anonymous
share_group
history-scope.key
```

为全局按时间分页增加索引：

```text
history_records(created_at DESC, id DESC)
```

游标签名不再使用 scope key。schema v2 在 `history_meta` 中保存随机 32 字节的 cursor HMAC key，数据库文件保持 `0600`；它只用于验证游标完整性，不承载访问权限。key 缺失时在 schema 初始化/显式维护中重新生成，只使旧游标失效；数据库本身损坏仍按不可用处理。该 key 随数据库重建而轮换，旧游标会返回“invalid cursor”，调用方从第一页重新开始；响应中不暴露 key。

导入 manifest（`memory/history-import-sources.json`，`0600`，原子写）升级为带 `format_version: 2` 的格式。每个源记录继续保存路径、文件指纹、批次、截止时间和错误，并额外保存该批次的 `import_root`：即用户传给 `history import` 的那个目录本身的规范化绝对路径及其文件系统 device + inode。传入单个文件时，`import_root` 是该文件的父目录。`import_root` 下的嵌套目录共享这一根标识，不再为每层目录分别计算。

挂载保护和 `reanchor-source` 都只使用这一个 `import_root` 定义。manifest 无法识别版本或校验失败时，导入和 rebuild 拒绝执行，不能用空 manifest 覆盖。

`history_batches`、`history_sources`、导入 manifest 和 `DeletionIntent` 继续保留，用于：

- 增量水位；
- 源文件指纹与保留期同步；
- 归档或源日志删除前先隐藏；
- 删除意图完成后确认。

版本处理必须 fail closed：

- 检测到 schema v1、`history-scope.key` 或无法识别版本的 manifest 时，新版本拒绝打开写入并报告不兼容，不自动迁移、不自动降级、不删除旧文件。
- 只有明确的 schema v2 才可读写。v2 数据库损坏时由操作者显式执行重建。重建只回放归档，以及导入 manifest 已经记录的批次；它不会扫描 task-logs 根目录发现新文件，也不会接受源文件新追加的内容。新文件或内容变化仍必须由显式 `history import` 处理。
- 运行时自动维护不能把“schema 不认识”解释成空数据库。数据库不能反向覆盖归档、task logs 或 M2。

## 查询与提示词

- `history` 工具读取同一份全局索引，不再接受或推导 scope。
- 工具的 `project` 参数只能过滤结果，不能扩大数据范围，因为已经没有渠道级数据范围。
- 搜索结果、游标和日志不携带任何 scope 标识。来源类型、项目等审计元数据可以保留并显示，但不能参与访问控制。
- 游标仍绑定动作、规范化查询词、项目、时间范围和 limit，并带服务端签名；只删除其中的 scope 绑定。
- 自动召回使用当前消息词项，在全局索引中按项目和时间过滤，仍然最多注入 3 条、最多 500 字符。
- 自动召回默认关闭；设置 `HISTORY_AUTO_RECALL=1` 后只对带用户消息的任务生效。scheduler 任务没有用户查询词，不触发自动召回；它仍可使用显式 `history` 工具。非私聊入口拒绝是渠道边界，不在召回层重复判断。
- 新归档最多在下一个 `HISTORY_INDEX_INTERVAL` 后进入索引，结果继续返回 `index_lag_ms`；本方案不承诺秒级可见性。
- 项目共享历史和 scheduler automation 不再单列 scope：全局模式下，所有已提交归档与导入记录天然可检索。

## 旧 task logs 迁移

不新增迁移引擎。继续使用现有幂等导入逻辑，但去掉匿名作用域：

```bash
botler history import --dry-run <task-logs-directory>
botler history import <task-logs-directory>
```

命令行为：

- dry-run 不创建数据库、密钥或 manifest，只返回 `accepted / duplicate / skipped / corrupt / expired`。
- 正式导入在数据库事务中写入记录与索引；重复执行只计为 duplicate。
- 导入只保留已经落盘的用户可见正文，跳过 self-heal、重复、纯命令最小日志、校验失败和空正文。
- 不修改、不移动、不删除源 task logs。
- 源文件缺失的自动删除必须带挂载故障保护：`import_root` 不存在、不可读、根标识变化或整批来源异常消失时停止删除并报告，不能把挂载故障当作删除请求。
- `im.json` 不参与导入；它缺少可靠身份且只是旧版最近窗口，保留为备份即可。
- 迁移不创建 M2 条目，不触发反思，不写入摘要。

## 删除边界

本方案只定义全局检索、导入、保留与重建。M2 `delete`、跨存储 `forget`、滚动摘要撤销、持久排除账本、删除锁顺序和崩溃恢复属于独立变更，见 [历史强删除、摘要撤销与持久排除](./history-forget-and-exclusions.md)；实现和验收也必须拆成独立批次。

当前批次只处理现有待处理 `DeletionIntent` 的隐藏与确认，不实现持久排除账本。因此，在后续批次完成前，不能把 `history rebuild` 视为强遗忘保证：如果某个删除结果既未从归档/源文件消失，也未从导入 manifest 中移除，重建仍可能回放该批次。持久排除账本与跨重建防复活验收必须在独立变更中补齐，不能由本方案隐式宣称已经满足。

## 保留策略

全局模式把 `TASK_LOG_RETENTION=0` 定义为“不自动删除源日志”：

- 源日志永不过期时，导入记录也没有人为截止时间；
- 配置为正 duration 时，源日志和对应历史副本使用同一截止时间，不能由数据库副本延长保留。

所有自动删除先通过同一挂载保护：

- “健康根”必须存在、可读、可枚举，且 `import_root` 的 device + inode 与 manifest 一致；目录是否为空不改变根身份；
- 根身份变化、目录不可读或不存在时，任何删除都暂停并报告，包括已知保留期到期的删除；
- 已知保留期到期且根健康的文件可以批量删除，不应用意外缺失比例限制；
- 根健康且该导入根当前跟踪的记录数 `n = 1` 时，缺失这 1 个源按真实单文件删除处理；即使该操作让目录变空也允许；
- 根健康且 `n >= 2` 时，一次意外缺失数量满足 `missing * 2 >= n` 就暂停删除并报告；空目录意味着 `missing = n`，因此一定暂停；

合法迁移或恢复 task-logs 目录后根 inode 会变化，必须由操作者显式重锚定，不能自动接受新根：

```bash
botler history reanchor-source /config/task-logs --yes
```

该本机命令只在导入锁内工作，并使用同一个 `import_root` 定义：先验证目标目录可读，再只校验仍应存在的 manifest 文件。已经按保留策略到期并由删除意图确认删除的批次，或已由 `history delete`/`forget` 完成删除的来源不要求文件仍存在；其余文件必须存在且 fingerprint 一致，之后才原子更新根标识。它不导入新文件、不删除记录。仍应存在的文件缺失或内容变化时拒绝重锚定，要求先走显式 `history import` 或删除流程。

本方案的服务器迁移建议显式使用 `TASK_LOG_RETENTION=0`，并在验证完成前保持源 `task-logs` 不变。

这是明确的兼容性变化：当前 scoped M3 把 `TASK_LOG_RETENTION=0` 视为“没有可计算保留期”并拒绝导入；全局 v2 允许在源日志本身不自动删除时导入。升级前必须检查现有 `.env`/Docker environment，确认操作者确实接受长期保留源 task logs，未确认前不得自动导入。

## 初始回填与可见延迟

已有 `conversations-v2/` 不需要手工转换：

- 全局 v2 首次启动时，后台维护立即扫描所有已提交会话归档并写入全局索引；
- 之后按 `HISTORY_INDEX_INTERVAL` 增量继续；
- 首次回填完成前，搜索结果可先返回已提交部分并携带 `index_lag_ms`；
- 服务器迁移可在启动服务前显式运行一次 `history rebuild`，回放已有归档和 manifest 中已记录的导入批次；它不会发现 task-logs 目录中的新文件。

新归档没有实时索引保证：最迟在一个维护周期后可见，或由操作者显式执行重建立即完成。

## 迁移命令契约

不新增 `history migrate` 子命令。迁移命令就是简化后的 `history import`，避免再维护一条等价路径。

运行迁移版本必须满足：

1. `botler history status` 的稳定模式字段为 `global`；
2. 数据库创建后 `schema_version = 2`；
3. `history import` 不要求 `--anonymous`；
4. `TASK_LOG_RETENTION=0` 可用，并在报告中保持 `expired = 0`；
5. 如果检测到旧 schema v1、`history-scope.key` 或无法识别版本的 manifest，拒绝启动和写入，由操作者决定是否移走派生副本后重来；成功迁移后的 v2 manifest 可继续用于幂等重跑。

服务器执行步骤、停止条件、验收和回滚见 [Task logs 迁移手册](../migrations/migrate-task-logs-to-global-history.md)。

## 实施清单

1. schema 升级为 v2，删除 scope 列和密钥，增加全局时间索引。
2. 简化查询、游标、导入、删除和状态接口，删除全部匿名限制；游标 key 存在数据库 meta 中并随重建轮换；状态始终报告 `store_mode=global`。
3. 新会话归档直接写入全局索引；不再写 `HistoryRef` / `HistoryAccess`。
4. `history` 工具和自动召回面向带用户消息的任务使用全局索引；合并删除召回层渠道判断、`IsGroup`、group session、群聊 M2 规则和 `MEMORY_GROUP_WRITE`，并在渠道入口拒绝非私聊事件。
5. 支持 `TASK_LOG_RETENTION=0` 和正保留期同步；加入稳定根身份、挂载/意外缺失保护及 `history reanchor-source`。
6. 首次启动自动回填已有 `conversations-v2/`；rebuild 只回放 manifest 已记录批次，不扫描发现新源；游标继续绑定查询、项目、时间范围和 limit。
7. 增加跨渠道、旧日志导入、幂等、挂载缺失保护、根重锚定、源删除同步和“非私聊不会进入 dispatch”的测试。
8. 发布包含 v2 的 Docker 镜像后，按迁移手册执行一次 task-log 导入。

强删除、摘要撤销和持久排除记录作为独立变更实现，见 [历史强删除、摘要撤销与持久排除](./history-forget-and-exclusions.md)。

## 验收

- 新 Telegram 对话在一个 `HISTORY_INDEX_INTERVAL` 内或显式重建后能在 WeChat 的历史搜索中出现，反之亦然。
- 旧 task logs 导入后无需 `--anonymous` 即可从所有渠道检索。
- 开启自动召回后，当前用户消息能跨渠道命中旧原文。
- 已有 `conversations-v2/` 在首次全局 v2 启动时自动进入索引，无需人工迁移 SQLite。
- 重复迁移不新增重复记录。
- 挂载保护按同一套判定验收：根健康且 `n=1` 时缺失唯一来源（包括空目录）会先隐藏再删除；根健康且 `n>=2` 时缺失不少于一半会暂停；根标识变化/不可读始终暂停；到期删除在根健康时可按策略批量执行。
- 不生成或读取 scope key、`scope_id` 或匿名作用域；来源元数据可保留用于审计，但不得参与访问控制或作为 scope 输出。
- M2 `memory/store`、项目经验和提案数据不受迁移影响。
- 代码库中不再存在群聊专用 M2/M3 权限、配置开关或运行期分支；非私聊消息不会进入 dispatch。
