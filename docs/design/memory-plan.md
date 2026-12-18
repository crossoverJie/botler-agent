# Botler 永久记忆方案（评估与路线）

状态：第 0 步（身份与会话隔离）与第一阶段（M2-lite 显式记忆 CRUD、预算、暂存/提交、`/memory` 命令、注入与日志边界）已通过 PR #22 合并到 `main`；第二阶段前半（持久化提案队列与项目经验审批）已通过 PR #23 合并到 `main`；第二阶段后半（M1 摘要）、第三阶段（后台反思）、M3 历史检索与 M4 向量检索尚未实现。
来源：从 [`go-rewrite-adk-go.md`](./go-rewrite-adk-go.md) §11 抽取为独立文档；当前 `main` 为 Go 实现（Go 1.27 + adk-go v2.7.1 + 自研工具循环），记忆功能已按 §3.1 分阶段落地（第 0 步、第一阶段与第二阶段前半已实现，其余阶段状态见 §3.1 实现状态表）。§4 的落地取舍参考了 hermes-agent 源码（文件对照见 §4.7）。§3 已纳入两轮代码核对：身份/会话隔离、两阶段路由、日志脱敏边界、注入点分层、写入一致性、删除/墓碑、并发与跨进程锁、预算口径。
范围：长期记忆（跨轮次、跨重启、跨项目）的方案评估与分期路线；不影响现有"每任务新建一次性 Agent"的对等实现。

---

## 1. 现状（M0 基线，实现前状态）

> 注：本节记录实现前基线，便于对照方案动机；第 0 步已完成，会话隔离与旧 `im.json` 处理见 §3.2。

- 只有"最近 5 轮用户可见对话"（`conversations/im.json`，实现见 `internal/conversation/store.go`：只存 user-visible 文本，不含 thinking / 工具调用 / 工具结果），**旧轮次被物理覆盖**，不是压缩，是丢弃。
- **当前最近对话是跨渠道、跨私聊/群聊共享的 `im` 会话**：`conversation.IMSessionKey = "im"`，Telegram / WeChat 共用同一文件，`ShouldLoadRecentTurns` 对所有 IM 来源注入，路由与执行 prompt 都会带它。私聊内容可能进入群聊回复；一旦加 M1 摘要，混合内容还会被长期固化。这是**现有隐私缺陷**，必须在任何记忆功能之前修复（§3.2）。
- 任务之间没有任何共享状态，system prompt 每次重建（`runner.go` 拼项目约定 + 最近对话块）。
- 因此"上周说过的事"、"跨项目关联（记账里买了香蕉 → 烹饪里吃掉）"都做不到。
- **两层路由**（`runner.go`）：Phase 1 只凭"项目名 + AGENTS.md 前 300 字 + 最近对话"决定项目；单项目部署时 `routeProject` 直接短路返回该项目，**根本不调用路由 LLM**；无法确定时直接返回 `UNKNOWN` 兜底，**不会进入 Phase 2**。纯记忆意图要在单项目、多项目、带图、混合任务下都走到预期分支，必须重排短路顺序（§3.6）。
- **身份信息目前缺失**：`dispatch.Options` 只有 `Recipient`（推送目标）和固定 `SessionKey: "im"`。Telegram 传的 `Recipient.UserID` 是 `chatID`，`message.Chat` 未解析 `type`，也没有把发送者 `from.ID` 传进来；WeChat 的 `Recipient.UserID` 是发送者 `fromUserID`。tier 1/3 需要 `(source, conversation_or_principal, project)` / `(source, principal_id)` 和群聊标记，必须先补齐身份字段（§3.2）。
- **日志当前记录完整上下文**：`logs.CollectTaskLog` 会把完整 `SystemPrompt`、工具入参 `Arguments`、工具返回 `ResultText`、`Conversation`（含 toolResult）与 `Routing.Prompt` 写进 `task-logs/*.jsonl` 并暴露给 WebUI；渠道 `logf` 还会把用户文本截短后打到 stderr。接入记忆前必须先明确日志边界并做脱敏（§7）。
- 注入点**不在 `agentrt.Request`**：`agentrt.Request` 是工具循环内单次模型请求的底层结构（adk adapter 每次调模型都经过它），不应在那里做记忆召回。记忆读取与注入应放在 `runner` 任务入口/prompt 拼装阶段（与 `conversation.LoadRecentTurns` 同级，见 `runner.go` Phase 2），`agentrt` 工具循环与 `Request` 结构不需要改。
- 当前没有任何斜杠命令解析层：所有渠道文本都会进入 dispatch → 路由/LLM。`/memory ...` 必须在前置层确定性拦截（§3.7）。
- 任务执行中写入与校验/提交不在同一阶段：`dispatch` 在 `runner.RunTask` 返回后才做 `validateState`、自愈重试和 `CommitIfChanged`。记忆写入若直接落盘，可能出现"任务最终失败但记忆已保存成功事实"，需要按任务暂存提交（§3.9）。另外 `runner.RunTask` 对模型 `StopError`/`Aborted`/工具轮次上限仍返回 `err == nil`，`dispatch` 在 `Mutated=false` 时可能把这类执行失败记为 `StatusSuccess`；`safety.CommitIfChanged` 也不返回结果（非 Git 目录跳过、commit 失败仅打日志）。记忆提交不能只看 `finalStatus`，需要显式执行结果判定（§3.9）。

## 2. 候选方案

| 方案 | 内容 | 成本 | 收益 | 风险 |
|---|---|---|---|---|
| **M0** | 保持现状（本期基线） | 0 | 无 | 无 |
| **M1** | 历史**追加**而非覆盖 + 滚动摘要（LLM 压缩旧轮次为短摘要） | 低：1 张表/文件 + 1 次额外 LLM 调用 | 跨重启连续、长对话不失忆 | 摘要必然有损；需会话隔离、RESET 语义、"摘要不进 git" |
| **M2** | 显式事实库：**单个 `memory` 工具**（scope + 可选 project + 批量 add/patch/remove，带 id/version 与 list/read）+ 分层命名空间 | 中：工具 + 存储 + 检索 | 精确、可审计、可删除、跨项目关联 | 依赖模型主动写入；需要写入门槛、纯记忆意图路由与一致性规则 |
| **M3** | SQLite + FTS5 全量历史索引，按当前消息检索 top-K（检索形态参考 Hermes `session_search`：无 LLM、多模式查询） | 中：`modernc.org/sqlite`（CGO-free） | 无需向量服务即可做关键词召回，容量大 | 中文分词/短查询；FTS5 `trigram` 对 1–2 字查询无命中 |
| **M4** | 向量检索（embedding + 暴力余弦或 sqlite-vec） | 高：需 embedding 端点 + 调优 | 语义召回最好 | 自建网关未必有 embedding；sqlite-vec 需 CGO；成本与延迟 |
| **M5** | 用 adk-go 的 `memory.Service` 做接口，后端实现 M2/M3 | 低（接口只有 2 个方法） | 未来可接 runner/compaction | **只有 B 方案能直接复用 adk-go 的两个记忆工具**；A/C 只能借鉴注入思路。接口很薄，收益主要是"不锁死" |

## 3. 建议路线

**当前版本：第 0 步、第一阶段（M2-lite）与第二阶段前半（持久化提案队列与项目经验审批）已实现；第二阶段后半（M1）、第三阶段（后台反思）与 M3/M4 尚未实现。** 没有在 `agentrt.Request` 预留字段，也没有改 `agentrt` 工具循环；记忆注入放在 `runner` 的 prompt 拼装层（输入 `Identity`、选中项目、用户消息，输出注入块）。现有校验、提交与消息流保持不变。注意这**不等于**已经能用 adk-go 的 `memory.Service` 或两个记忆工具（那需要 B 方案的 session/工具接口）。

### 3.1 分期（先做什么）

先解决身份/会话隔离、删除与日志边界、显式记忆 CRUD，再上摘要、后台反思与自动写入：

**实现状态（PR #22 / PR #23）**

| 阶段 / 能力 | 状态 | 说明 |
|---|---|---|
| 第 0 步：身份与会话隔离 | ✅ 已实现 | `identity.Identity` 全链路透传；按 `(channel, conversation)` 隔离最近对话（Telegram 私聊/群聊分开、WeChat 按发送者、CLI/scheduler 不读写 IM 会话）；Telegram 解析 `chat.type`/`from.ID`（缺失类型按群聊失败关闭）；旧 `im.json` 隔离为 `legacy-im.json`；跨进程 `flock` 与原子写 |
| 第一阶段：M2-lite 显式记忆 CRUD | ✅ 已实现 | `personal/project/global` 命名空间与归属/权限校验；单 `memory` 工具批量 `add/patch/remove/list/read`（稳定 `id+version`、归一化 `oldText`、批量原子校验）；字符预算与超限策略；墓碑；注入模式扫描；原子写/备份/损坏保护/全局 `flock`；任务级暂存与按 `ExecutionOK`+校验提交；`self-heal` 禁用记忆工具；启动清理崩溃遗留 pending；内存错误使用类型化错误（`ErrorSummary`），`forget --match` 部分失败时报告已删除条目/namespace 数 |
| 第一阶段：`/memory` 命令与 CLI | ✅ 已实现 | `/memory add / list / read / delete / forget --yes / --match / clear` 前置确定性拦截；`botler memory ...` 复用同一命令层 |
| 第一阶段：注入、路由与输出清理 | ✅ 已实现 | 确定性记忆意图分类；纯记忆请求在单项目短路前走 `__memory__`；混合任务暴露可写记忆工具；普通任务只读；带图不吞；执行阶段注入 `<memory-context>` / `<project-lessons>`，路由阶段注入小型 global 摘要；护栏说明；回复剥离复述围栏；tool-cap 不泄露记忆内容 |
| 第一阶段：项目经验文件注入 | ✅ 已实现 | 读取 `memory/projects/<project>.md`，在选中项目时以 `<project-lessons>` 注入，受 `PROJECT_LESSONS_MAX_CHARS` 预算限制；文件自动维护/审批写入已在第二阶段前半实现 |
| 第一阶段：日志边界与 Git 反馈 | ✅ 已实现 | TaskLog 脱敏注入块与 `memory` 工具载荷；`/memory` 命令最小日志；`MEMORY_STRICT_LOG=1` 最小日志与渠道正文抑制；`ExecutionOK`/`StopReason` 审计字段；`CommitIfChangedResults` Git 失败追加回复警告 |
| 第一阶段：`/memory pending / show / approve / reject` | ✅ 已实现（PR #23） | 持久化提案队列（`memory/proposals/<pending\|ended>/`）、`pending/show/approve/reject` 命令与 CLI、权限与版本复检、`applying` 崩溃恢复、标签/墓碑应用 ID、待审上限/有效期/保留期配置；见[第二阶段前半计划](./memory-phase-2a-approval-queue.md) |
| 第 0 步：旧 `im.json` 手工导入 | ⬜ 未实现 | 旧共享文件仅隔离为 `legacy-im.json` 只读保留，不自动归属、不注入；尚无用户确认后的导入命令或界面 |
| 第二阶段：项目经验文件自动维护与审批 | ✅ 已实现（PR #23，本机提交入口） | `botler memory propose-lesson <project>` 从 stdin 读取候选 Markdown；规范化、预算、围栏扫描、symlink 校验、版本记录与 `.bak` 备份；批准后整文件原子替换并在下一次路由注入；不注册为 `/memory` 子命令或 Agent 工具 |
| 第二阶段：M1 对话追加与滚动摘要 | ⬜ 未实现 | 目前仍为最近 N 轮覆盖式窗口；归档、epoch、单飞与失败回退见[第二阶段后半计划](./memory-phase-2b-rolling-summary.md) |
| 记忆展示客户端 | ⬜ 不在本计划内 | WebUI 不增加记忆页面；后续客户端统一转向 mygo 桌面端，桌面端入口和授权协议另行设计，不由记忆后端实现预设 |
| 第三阶段：后台反思 / 自动提取 / 审批 | ✅ 已实现 | 持久私聊交付成功后才触发；确定性信号、进程内完成缓存、独立无工具 reviewer、持久预算/冷却、严格候选校验和全部 `pending` 入队；见[第三阶段计划](./memory-phase-3-reflection.md) |
| 后续：M3 SQLite + FTS5 历史检索 | ⬜ 尚未立项 | 先按[验证与实施方案](./memory-phase-m3-history-search.md)验证静态构建、中文短查询和日志导入，通过后再写功能代码；`MEMORY_RECALL_MAX_CHARS` 仍只作预算预留 |
| 后续：M4 向量检索 | ⬜ 不做（暂缓） | 触发条件不变 |
| M5 adk-go `memory.Service` 接口 | ⬜ 未采用 | 当前实现沿用自研工具循环；接口仅作未来参考 |

> 说明：§3.2–§3.10 仍按目标规范描述各模块行为；若规范细节与实现存在取舍，以本状态表和实现代码/测试为准。目前已知取舍包括：`MEMORY_GROUP_WRITE=1` 仅放开群聊 personal（不放开 tier 2/global）；`/memory list` 省略 scope 时默认 personal；`/memory add` 使用 `--scope` / `--project` 选项且省略 scope 时按默认 scope（私聊/CLI 为 global，群聊为 personal）。

## 后续实施计划与依赖

1. ✅ [第二阶段前半：持久化提案与项目经验审批](./memory-phase-2a-approval-queue.md)（PR #23 已合并）。审批队列与项目经验本机提交入口已可用；后续清理和后台反思复用这个队列。
2. 2a 稳定后进入两条独立开发线：一条实施[第二阶段后半：会话历史与滚动摘要](./memory-phase-2b-rolling-summary.md)，另一条实施[第三阶段：交付后的受限反思](./memory-phase-3-reflection.md)。反思只依赖审批队列，只使用本次已交付任务的快照，不读取会话摘要，也不等待归档存储；交付成功事件和进程内缓存由第三阶段自己实现。
3. [M3：SQLite 与 FTS5 历史检索](./memory-phase-m3-history-search.md)。它依赖 2b 确定的归档格式、保留期和清理边界，先完成构建、中文短查询和导入门禁；验证失败就继续使用显式记忆和有界关键词读取，不把实验依赖带入发布构建。

`legacy-im.json` 的人工归属导入没有新增计划：它缺少身份，自动导入会破坏刚建立的隔离边界。文件继续只读隔离；以后只有在存在明确产品需求、目标会话选择和确认协议时才能单独设计。

记忆管理当前只有 IM 和 CLI 两个入口。不增加任何 WebUI 记忆 API 或页面；后续如果 mygo 桌面端需要展示、搜索或审批，应另写客户端与接口计划，并复用后端已有的 scope、版本和审批权限，不能绕过它们。

- **第 0 步（独立于记忆，优先修复）**：按渠道 + 会话隔离最近对话，补齐 `Identity` 传递；旧 `im.json` 因无身份信息隔离处理，不自动归属任何人（§3.2）。同时消除跨渠道/私聊群聊串话这个既有隐私 bug。
- **第一阶段（M2-lite，显式记忆 CRUD）**：条目库 + 落盘锁/版本；单 `memory` 工具（add/patch/remove + list/read，按稳定 id 与版本），且**只有框架判定为明确记忆意图时才暴露写工具**（§3.4）；前置 `/memory` 命令；runner 注入与护栏；任务结束按显式执行结果暂存/提交；删除与墓碑；日志边界/严格模式（渠道入口即抑制正文日志）。管理入口只走 IM 和 CLI，不增加 WebUI 页面；群聊默认只读。**不启用后台反思、不自动提取、不做 M1 摘要、不做存量历史导入**。
- **第二阶段**：在已隔离的会话上做 M1 追加历史 + 滚动摘要；支持手工/待批准的项目经验文件（项目经验审批已完成，M1 摘要待实现）。展示入口仍只包括 IM 和 CLI；mygo 桌面端不在这一阶段实现。
- **第三阶段**：后台反思/自动提取——只提交带 provenance 的 `pending` 候选，由第二阶段前半的审批队列应用；补 prompt injection 对抗测试。
- **后续（M3，原 v3.2）**：全量历史入 SQLite + FTS5；存量 `task-logs` 只能导入为无身份归属的历史归档，不直接写成个人 tier 记忆。**M4 暂不做**（触发条件：出现"关键词召回明显不够用"的真实抱怨，且用户确认可用的 embedding 端点）。

**M3 FTS5 前置确认**：`modernc.org/sqlite` 的默认构建是否带 FTS5（若需要 build tag，会牵动静态构建）；不确认就先用 M2 的朴素关键词匹配。

### 3.2 身份与会话隔离

**第 0 步先修会话隔离**：最近对话、摘要、归档的 key 不再共享 `"im"`，改为按 `(channel, conversationID)` 生成（私聊与群聊分开、渠道之间分开，例如 `telegram:dm:<chatId>`、`telegram:group:<chatId>`、`wechat:dm:<fromUserID>`）。路由 prompt、执行 prompt、M1 摘要/归档、`clear_conversation_context` 都使用同一个会话 key；scheduler / CLI 仍不读 IM 会话。旧 `conversations/im.json` 没有身份字段，**不得自动归属**给某个人或群：迁移时改名为 `legacy-im.json`（或 quarantine 目录）只读保留，默认不注入、不参与摘要，用户确认后才可手工导入。

**Identity 结构**（加入 `dispatch.Options` 并透传到 `runner.LogContext` / 工具上下文）：

```
Identity {
  Channel        string // telegram / wechat / cli / scheduler
  ConversationID string // 私聊=对端/聊天 id；群聊=群 id
  PrincipalID    string // 发送者 id（Telegram from.ID / WeChat fromUserID）
  IsGroup        bool   // Telegram chat.type != "private"
}
```

- Telegram：解析 `message.Chat.Type`，`PrincipalID = message.From.ID`（记忆归属），`ConversationID = message.Chat.ID`（会话与群标识），保留现有 `Recipient`（推送目标）；WeChat：`PrincipalID` / `ConversationID` 均为 `fromUserID`（iLink 为私聊）；CLI：`Channel=cli`、`PrincipalID=local`、`ConversationID=""`；scheduler：`Channel=scheduler`、无用户身份。
- 记忆的 tier 归属**只使用 `Identity`**；tier 1 的 `conversation_or_principal` 在私聊取 `PrincipalID`、群聊取 `ConversationID`。
- 跨渠道主体：tier 3 若按 `(channel, principal_id)` 存，同一主人在微信和 Telegram 会各有一份全局记忆。**建议默认**：引入"规范 owner principal"映射（配置 `MEMORY_PRINCIPAL_ALIASES` 或 owner id 清单，把各渠道的 owner 映射到同一 principal）；未配置时退化为 `(channel, principal_id)`，不做跨渠道共享，文档明确告知。群聊成员永远不是 owner，不能触碰 tier 3。

| 场景 | tier 1（个人） | tier 2（项目） | tier 3（全局） |
|---|---|---|---|
| IM 私聊 | `(channel, principal_id, project)`，`project` 可为空 | `(project)`，显式参数 | `(canonical_owner)`；未配置别名时 `(channel, principal_id)` |
| IM 群聊（`IsGroup`） | `(channel, conversation_id, project)`，`project` 可为空；**默认只读**；开启 `MEMORY_GROUP_WRITE=1` 后仅显式请求/`/memory` 可写 | `(project)`，显式参数；群聊不写（只读） | **永不读/写** |
| CLI | `(cli, local, project)`，`project` 可为空 | 显式参数 | 允许，映射到本地 principal（可通过别名并入 owner） |
| scheduler | **不读/写**（默认） | **仅 tier 2**，需显式 `project` | **不读/写** |
| `__scheduler__` 虚拟路由 | 不暴露 `memory` 工具 | — | — |
| `__memory__` 虚拟路由（纯记忆意图，§3.6） | 沿用来源 `Identity` 规则 | `project` 参数必填 | 非群聊才可读/写 |
| 多项目任务 | `project` 省略时：仅当选中项目唯一才默认取它，否则必须显式提供（或空值表示不带项目的个人记忆） | `project` 必填，且必须是当前选中项目（`__memory__` 路由下可为已知项目） | 无项目维度 |

- 身份缺失时**默认失败关闭**：无法判定 `IsGroup` / `PrincipalID` 时按群聊/只读处理，不写 tier 3。

### 3.3 存储、条目模型、锁与版本

- 存储放 `BOTLER_CONFIG_DIR/memory/`（**不在 `DATA_ROOT`**，不进 git、不参与校验/提交）；目录 0700、文件 0600；路径使用不透明 ID（SHA-256），不拼接渠道原始 ID。
- 三层命名空间（沿用 `v2` 分支已定稿的模型，原文见该分支 `docs/design/rust-rewrite-v2.md` §4.3，实现参照 `crates/botler/src/memory.rs`；与每任务一次性 Agent 不冲突）：
  - tier 1 个人会话（默认写入目标）：`(source, conversation_or_principal, project)`；`project` 可为空字符串（表示会话/个人级、不挂项目的记忆）
  - tier 2 项目共享：`(project)`，必须显式提供 `project` 才写
  - tier 3 用户全局：规范 principal，需显式参数 + 提示词约束（仅"用户明确要求记住"或"任务必需的非敏感事实"；健康/关系/精确定位/凭据永不自动写入）
- 群聊永不读 tier 3，也永不写 tier 3。
- **条目模型**：每条事实独立存储（JSON 行或 `§` 分隔块），至少包含：`id`（稳定、不随内容/位置变化）、`version`（每次修改递增）、`created_at/updated_at`、`tier` 与命名空间键、正文、`provenance`（`user_explicit` / `reflection` / `import` / `group_member` 等）与信任级别。`id`/`version` 用于可靠寻址、乐观并发和删除后的墓碑检查；注入摘要应为可见条目带上 `id`。
- **跨进程文件锁（必须）**：除进程内互斥外，所有记忆 read-modify-write 使用 `flock`（或等价系统文件锁）覆盖"读 → 校验 → 写临时文件 → rename → 目录 fsync"，带超时；原因：后台服务运行时用户仍可能执行 `./botler "message"`（CLI 一把梭）。M1 摘要/对话归档与 M3 SQLite（WAL + busy_timeout）同样要防并发。
- **损坏保护**：写入用原子写 + 备份；若文件被外部编辑成无法无损往返的结构（drift）或现有文件不可读，**拒绝写入**并给出 `.bak` 与修复指引，绝不把不可读文件当空文件覆盖。

### 3.4 工具与读取/管理接口

- **单工具 + 批量 + 读取**：一个 `memory` 工具替代多个独立工具。参数：`scope`（personal / project / global，对应 tier 1/2/3）、可选 `project`（规则见 §3.2 表格）、`operations[]`。操作：
  - `add`：返回新条目 `id`、`version`、用量；写入同样受校验/扫描/预算限制。
  - `patch` / `remove`：首选按 `id` + expected `version` 定位（版本不匹配则拒绝并要求先 `read`/`list`）；唯一子串 `old_text`（匹配前做引号/破折号/空白归一化）保留为便利入口，未命中时返回 `closest_entries` 和当前条目摘要；`patch` 只改条目里的一个 span，其余保留。
  - `list` / `read`：按 `scope` / `project` 过滤、分页（offset/cursor/limit）返回条目 `id`/`version`/正文/用量；**必须有**，因为注入摘要会按 1500 字符预算截断，模型需要能可靠访问被截断的条目，不能只靠 prompt 摘要 + 子串修改。
  - 一次调用是一个批次，**字符上限只校验最终结果**——模型可以在同一个 batch 里先删/缩旧条目再 add 新条目。
  - 参数不接受任何文件路径，避免绕过 `safePath` 语义（实现上只写配置目录）。`project` 只做命名空间校验（必须是已知一级子项目名；普通任务只能写当前选中的项目，`__memory__` 下可写已知项目）。
  - 工具在普通数据项目执行与 `__memory__` 路由下提供；`__scheduler__` 路由与 self-heal 阶段不暴露；scheduler 来源任务不暴露 tier 1/3 写入。
- **框架门控写入（第一阶段执行约束）**：普通任务**不默认暴露写工具**。只有框架的确定性判定命中"用户明确记忆意图"时，才在本次执行中暴露 `memory`：`/memory` 命令、强记忆意图前置检测命中的 `__memory__` 请求，以及同一规则命中的混合任务（如"记住 X，顺便记一笔账"）。普通任务或无法确定时不暴露写工具（模型无法自行“提取”记忆）；用户仍可直接用 `/memory add`。判定规则要有单元测试，不能把"帮我记一笔账"这类数据操作误判成记忆意图；工具描述只是第二道防线，不是约束来源。
- **管理命令与 CLI 对齐**：`/memory list [scope] [project] [cursor]`、`/memory read <id>`、`/memory delete <id>`、`/memory forget <id|--match ...>`（见 §3.10）、`/memory clear [scope] [project]`、`/memory pending / approve / reject`，以及 `botler memory ...` CLI 共用同一组校验与分页。不增加 WebUI 记忆入口；未来的 mygo 桌面端只能调用同一组经过权限校验的操作。

### 3.5 字符预算与超限策略

- **注入预算（统一口径）**：`MEMORY_INJECT_MAX_CHARS` 默认 1500，覆盖**常驻记忆摘要 + M3 召回合計**。默认子配额：常驻摘要 ≤ 1000（各 tier 默认 personal 400 / project 400 / global 200，合计 ≤ 1000；路由阶段 tier 3 摘要 ≤ 300 计入该额度），M3 召回 ≤ 500；未用满的配额可互相借用。注入块头显示用量百分比（如 `[67% — 268/400 chars]`）。
- **写入容量**：每个 scope 的字符上限即注入子配额；写超限**不自动裁剪/丢弃**，直接拒绝并返回"超出多少字符 + 当前条目 + 用量"，由模型在同一轮内整理后重试；同一轮连续失败 3 次返回终态，避免小模型在满容量时循环耗尽预算。成功响应只报告用量与条目数，**不回显条目列表**（`list`/`read` 另议）。读侧保留硬预算兜底：仍超出时按时间倒序截断并标 `[truncated]`。
- **项目经验文件独立预算**：`BOTLER_CONFIG_DIR/memory/projects/<project>.md` 不计入 1500 记忆预算，单独 `PROJECT_LESSONS_MAX_CHARS`（默认 800 字符/项目；多项目选中时共用 800，超出按项目顺序截断并标记）；只在该项目被路由到时注入（随项目 AGENTS.md 之后），写入侧超限同样拒绝/要求整理。

### 3.6 路由：纯记忆意图、路由阶段可见性与短路顺序

- **先调整短路顺序**：在单项目短路（`len(projects) == 1`）和调用路由 LLM 之前，先做确定性前置判断：
  1. `/memory ...` 命令在更早的 dispatch 层已拦截（§3.7），不进入本节；
  2. 强记忆意图检测（如"记住…""以后都…""忘掉…"等规则表，类似 greeting 短路）：
     - 若整条消息是纯记忆请求（无数据操作/图片），直接走 `__memory__` 虚拟路由，**单项目部署也必须走到这个分支**；
     - 若消息是"记住 X，同时顺便记一笔数据"的**混合任务**，仍走真实项目执行，但执行工具集中保留 `memory` 工具（按 §3.2 处理多项目 `project` 参数）；
     - 带图片的纯记忆请求单独定义：图片仍需按现有逻辑落到附件项目或明确询问；不确定时不要走纯记忆短路（不得吞掉图片）；
  3. 其余情况保留现有单项目短路 / 路由 LLM / `UNKNOWN` 兜底；路由 LLM 还应新增 `__memory__` 候选（仅用于纯记忆管理，不与真实项目冲突时选它，关键词只能在真实项目匹配之后作别名兜底）。
- **默认写入 scope 与群聊策略**：私聊 owner / CLI 的明确"记住…"默认 `global`（tier 3 的门槛本来就是"用户明确要求记住"）；**群聊默认只读、不写入**（读取 tier 1(group) + tier 2，永不读/写 tier 3）。如显式开启 `MEMORY_GROUP_WRITE=1`，群聊中只有明确记忆请求或 `/memory` 命令可写，默认 `personal`（tier 1 group），`project` 可为空（`""` 表示该群会话级、不挂项目的记忆）或显式项目名；群聊永不写 tier 3，也不自动写 tier 2 / 不触发自动提取。消息明确提到具体项目或任务上下文可判定时，用 `project` 参数写 tier 2 / personal（受同一群聊开关与显式请求约束）。`/memory` 命令必须显式给出或按同样默认规则解析，不留给模型随意猜。
- **路由阶段注入记忆**：Phase 1 本来就带最近对话；再注入一份**小的 tier 3（owner）摘要**（上限默认 300 字符，计入注入预算的子额度），让"按老地方记一笔"这类依赖长期偏好/别名的消息能正确路由。tier 2 在项目确定前不注入，Phase 2 再注入。路由 prompt 会被记入 `TaskLog.Routing.Prompt`，必须同样脱敏（§7）。
- `__memory__` 的 `loadSystemPrompt` 返回基础 prompt + 记忆工具使用说明（无数据项目约定）；执行工具集只含 `memory`（不暴露 `write/edit/run/schedule`）。

### 3.7 前置命令路由（确定性、不经过 LLM）

- 在 `dispatch`（进入 `runner`/路由之前）增加确定性命令分发：仅识别 `/memory` 开头且后跟空白/子命令的消息，绝不交给 LLM。命令见 §3.4；未知子命令返回用法帮助。`/memory` 命令结果直接作为回复返回，不触发路由、不进入 `__memory__` 路由，也不触发后台反思。
- 命令层复用同一存储、同 `Identity` 与 tier 规则（群聊不能 list/clear/read 全局；scheduler 无权限）；只接受已通过渠道 allowlist 的发送者。
- 命令回复可能包含记忆原文（如 `list`/`read`），**不得原样写入 TaskLog**：为该类任务记最小日志（仅命令名、操作数量、ids，不含条目内容），详见 §7。

### 3.8 注入点、护栏与输出清理

- **注入点分层**：在 `runner` 的 Phase 2 拼装阶段（`prompt.LoadSystemPrompt(selected)` 之后，与现有 `# 最近对话` 同级）动态追加记忆块、历史召回块、项目经验块和较早轮次的 `<conversation-summary>`；**不能只依赖修改内置 `DefaultSystemPrompt`**——用户外置的 `~/.botler-agent/system-prompt.md` 会覆盖默认模板且升级不会改用户文件。工具描述（tool schema）始终随请求发送，是护栏的主要载体；runner 追加块带同一套护栏说明。
- 长期记忆和 M3 历史召回分别用 `<memory-context>`、`<history-context>`，项目经验用 `<project-lessons>`，滚动摘要用 `<conversation-summary>`；每块都注明来源和它不是新的用户输入。摘要说明可能压缩失真，历史召回说明原文可能过时，二者都不能当成用户刚刚给出的精确事实。
- **写入护栏（工具描述 + prompt）**：
  - 只保存对话或工具结果中**有依据**的事实；禁止从话题、语气、用过的工具推断用户特质、角色、技能水平、情绪或偏好；一次性请求不升格为长期偏好，除非用户说了"总是 / 以后 / 记住"或表达了长期喜好。
  - 写成**陈述句事实**而非命令式（"用户偏好简洁回复" ✓；"回复要简洁" ✗——命令式措辞在后续任务会被当成指令，覆盖用户当前要求）。
  - 同一事实只写一个 scope，避免在多个层级重复堆积。
  - tier 2/3 的写入门槛与隐私红线照上（§7）；自动提取/群聊内容默认进 `pending`，不直接落共享层级。
- **过程性知识分流（借鉴 Hermes 的 memory vs skill 分工）**：任务流程、坑、用户对某类任务的纠正不放常驻记忆（会挤占每轮注入预算且与任务无关）。Hermes 放 skill（按需加载）；botler 的等价物是**按项目加载**：
  - 方案 A（倾向）：`BOTLER_CONFIG_DIR/memory/projects/<project>.md`，路由到该项目时注入；不进 DATA_ROOT / git；可由反思流程维护，但自动写入默认 `pending`。
  - 方案 B：直接改写项目 `AGENTS.md`（在 DATA_ROOT 内、进数据 git、可审计，但属于数据写入，会触发校验与提交，且自动生成的内容混进用户数据仓库）。
  - 内容标准借鉴 Hermes：**经验不是日志**——写"可泛化规则 + 一句为什么（机制）"，祈使句；不写日期、PR 号、事件叙述、用户原话摘录；同一教训只留一条，错了原地改；不重复 AGENTS.md/工具 schema 已教的内容。注意项目经验以祈使句进入 system prompt，等于把文本当指令执行；必须带 `provenance`/信任级别，自动提取或群聊来源的内容进入该文件前需人工审批（§7）。
- **输出清理（非流式）**：botler 渠道拿到的是聚合后的完整文本（不是流式 delta），在 `runner` 提取最终回复后、写入会话历史与发送前，统一剥掉模型复述的 `<memory-context>`、`<history-context>`、`<project-lessons>` 和 `<conversation-summary>` 围栏段。清理按明确标签的完整块进行，不能删除用户要求正常展示的普通文本或仅凭事实相似度判断。围栏只解决格式/回显，**不是提示注入的安全边界**。

### 3.9 写入一致性与任务生命周期

- **显式执行结果判定（不要只看 `finalStatus`）**：当前 `runner.RunTask` 对模型 `StopReason=error/aborted`、`ToolTurnCapHit`、无最终回复都返回 `err == nil`；`dispatch` 在 `Mutated=false` 时仍可能把这些执行失败记为 `StatusSuccess`；`safety.CommitIfChanged` 没有返回值（非 Git 项目跳过、commit 失败只打日志）。实现 M2-lite 时给 `runner.Result` 增加显式结果字段（并写入 `TaskLog` 供审计）：`ExecutionOK`（存在最终 assistant 回复、`StopReason` 不是 error/aborted、未命中工具轮次上限、不是失败文案回退）与 `StopReason`；记忆提交判定使用 `ExecutionOK` +（若 `Mutated`）`safety.ValidateState` 最终通过，而不是仅凭 `finalStatus`。
- **按来源确定性分层，不依赖模型自述**：
  - `/memory` 前置命令与 `__memory__` 纯记忆路由：操作成功且 `ExecutionOK=true` 即提交（纯记忆路由不依赖数据校验）。
  - 普通数据任务里 `memory` 工具的写操作：按 `taskID` **暂存**（`list/read` 可见已提交条目；写响应明确说"已暂存，任务成功后才保存"，不能宣称已保存）；只有 `ExecutionOK=true` 且（若有修改）最终 `ValidateState` 通过（含自愈修复后）且数据已落盘后才提交；`err != nil`、panic、`ExecutionOK=false`、`validation-failed`、自愈失败全部**丢弃**暂存。
  - self-heal 重试阶段不暴露 `memory` 工具（或拒绝其写操作），避免修复代理产生新记忆；原始任务在 `auto-fixed` 且 `ExecutionOK=true` 时按原样提交暂存。
  - 进程崩溃发生在暂存与提交之间：丢弃 pending（宁可不记，不记错误事实），记元数据日志（不含正文）；不做自动重放。
- **数据提交与 Git 的边界**：`CommitIfChanged` 改为（或新增函数）返回每个项目的结果（非 Git / 无变更 / 已提交 / Git 失败）。
  - **非 Git 项目**：数据已通过校验落盘即视为持久化成功，正常提交记忆（Git 只是可选版本化）。
  - **Git `add/status/commit` 失败**：沿用现有"警告不阻断"策略——数据已在磁盘且校验通过，记忆仍提交；但 `dispatch` 需把失败写入日志并在回复末尾追加警告（不能静默）；如产品希望 Git 失败时连记忆也不提交，需显式配置（不默认）。
- **提交失败必须反馈用户**：记忆提交本身失败、或暂存被丢弃时，`dispatch` 在返回给用户的回复末尾追加明确更正（如"⚠️ 本轮记忆变更未保存：任务未成功完成/写入失败"），并记元数据日志；不能只靠工具返回提示，因为模型可能已在最终回复里声称"已记住"。
- **并发与版本**：提交时按 `id` + `version` 校验暂存操作（条目在任务执行期间被别的路径修改/删除则拒绝并记警告，不覆盖）；`add` 幂等键可用 `taskID+op index` 防止重试重复写入；后台反思与命令写同样经过 `flock`。

### 3.10 删除、遗忘与墓碑

- **删除记忆条目（`/memory delete <id>`，默认）**：从 M2 条目库移除；丢弃引用该条目的 pending 操作；写入墓碑（归一化内容指纹 + 原 id），后台反思/导入提交前检查墓碑，避免从历史对话里重新抽回；**允许用户之后显式重新 `add` 同一事实**（显式操作覆盖墓碑）。已存在的 M1 摘要、M3 原始历史、备份不保证被改写——向用户明确这一点。
- **彻底遗忘（`/memory forget <id|--match ...>`，需确认）**：除删除条目外，还清理 pending、重建或丢弃受影响摘要块、从 M3 历史/索引中删除匹配记录、清除相关导入归档记录；备份文件可能仍保留旧内容直到轮转（需定义备份轮转/加密或明确提示）。自由文本摘要/日志无法保证逐字擦除——这是能力边界，不能假装"彻底"没有残留。
- **并发防复活**：所有写入/反思提交在锁内检查条目版本与墓碑；被删除条目后的在途反射写入被墓碑拦截（或进 pending 待批准）；用户显式 reinstatement 后允许重新写入并移除对应墓碑。

### 3.11 后台反思（第三阶段）与并发约束

- **独立一次性受限调用**：任务交付后的后台审阅（反映 Hermes 的 background review）不继承主任务的 `write/edit/run`，也不获得任何工具。模型只看有边界的任务快照并返回结构化 `add` 候选；框架重新校验、确定权限并通过审批队列提交，候选本身不能写文件或改变 scope。
- **按信号触发，不按固定轮数**：用户明显纠正（"不是这样/我说过/以后都…"）、写入校验失败并触发过自愈重试（`auto-fixed`/self-heal 信号）、`run` 脚本失败后修复成功、或每 N 条任务一次；`scheduler` 来源与纯查询任务跳过。一次审阅是一次额外 LLM 调用（Hermes 约 30K token/次），控制成本。
- **不要复用全局 `TaskContext`**：当前 `tools.TaskContext` 是包级全局变量（`SetTaskContext` / `GetTaskContext`），由 `dispatch` 的串行 `chain` 保证单任务独占；异步反思释放 `chain` 后会与下一条前景任务抢占 `current`。因此：
  - 反思必须**独立构造工具实例/显式传入作用域上下文**（身份、允许范围、只读限制），不调用 `SetTaskContext`，不依赖全局 `TaskContext`；
  - 不占用 `dispatch` 的 `chain`，在独立 goroutine 中运行，与前景任务通过 `flock` 串行化对记忆文件的写入；
  - 不挂 `RetryNotify`/通知观察者（类似 self-heal 传 `nil` observer），不触发重试提示推送；默认只写日志，可选的一行用户提示也走独立路径并默认关闭；
  - 异常/超时只记日志，不阻塞任务交付，不影响下一条消息。
- 若未来项目经验积累多了，再考虑借鉴 Curator（`agent/curator.py`）：空闲触发（默认 7 天 / 空闲 2 小时）、确定性修剪（active → stale 14 天 → archived 30 天，不调 LLM）+ 默认关闭的 LLM 合并；**只归档不删除**，pinned/locked 不动，有 backup/rollback。botler 现阶段不做。

### 3.12 M1 对话追加与滚动摘要（第二阶段）

- 在 §3.2 的**会话隔离**完成后，再在隔离后的会话上做按需追加：归档和摘要默认关闭；开启摘要后才保留超过最近 N 轮的原文，并把较早轮次压缩为独立摘要。原始记录默认保留 30 天、单会话 20 MiB、全局 200 MiB，到期或超限时连同引用它的摘要一起删除；需要长期保留的事实由 M2 明确保存。摘要失败时退化为仅保留最近 N 轮（记日志）。M1 摘要同样受 §3.10 删除/遗忘语义约束。
- **与 `clear_conversation_context` / RESET_CONTEXT 的边界**：清空会话必须同时**清掉当前活跃的最近轮次与滚动摘要**（并递增/切换会话 epoch，使旧摘要不再被注入），但**绝不影响 M2 长期记忆**；可检索归档在普通保留期内保留并记录 reset 分段边界，如需立即删除历史需另有显式命令和确认，不要隐式删。`clear_conversation_context` 工具目前直接调用 `conversation.ClearSession`，接入摘要后需要改为按会话 key + epoch 清理。
- **并发**：摘要生成是额外 LLM 调用，不能放在 `dispatch` 的串行锁内拖慢当前回复；也不能在锁外与下一条消息竞争写会话历史。设计为异步、按会话用独立的工作锁单飞：模型调用期间不持有数据锁，取得稳定轮次快照后释放；提交时重新检查 epoch、摘要版本和来源 ID，`clear/RESET`、保留清理和删除都会使旧结果失效。工作锁由进程在退出时释放，不在状态文件中保存租约。

### 3.13 M3 历史检索（后续）

- 全量历史入 SQLite，召回走 FTS5；tier/作用域过滤在 SQL 层完成；`modernc.org/sqlite` 保持 CGO-free（静态二进制不受影响）。检索形态参考 Hermes `session_search`（§4.6）：无额外 LLM 调用、支持 discovery / scroll / read / browse 多形态；`scheduler` 等自动化来源的会话可搜但**降权**；单条与窗口有字符上限。
- **中文短查询陷阱**：SQLite FTS5 的 `trigram` 只索引长度 ≥3 的 token，1–2 个汉字的查询（如"香蕉""咖啡"）无法命中；`unicode61` 对连续中文无分词能力。实现时按片段分流：所有长度 ≥2 的连续汉字走重叠 bigram，单个汉字走单独验收的 unigram 或有限 `LIKE`；只有非 CJK 的三字符及以上子串才走 trigram，一至两字符使用有界退化。各路径分别压测，不满足就先用 M2 的朴素关键词匹配。
- **存量历史导入边界**：现有 `task-logs` 有 `userMessage`/`replyText`/`projects`/`source`/`status` 等，但没有 sender/principal 与会话身份，且包含调度/CLI/自愈记录。只能导入为**无身份归属的历史归档**（过滤 `execute` 成功类记录，跳过 `self-heal`/`duplicate`，保留 source/project 以便过滤）；不得自动转成个人 tier 1/3 记忆，也不得自动触发反思抽取。导入命令需幂等（按 taskId/phase/startedAt 去重）并支持 dry-run。
- **副本生命周期与范围标识**：SQLite/FTS 是派生副本，必须跟随会话归档的保留期、容量清理和导入日志的源保留期删除。删除先写不含正文的意图，搜索按意图排除，数据库事务同步删除正文和 FTS，未完成状态必须报告。数据库只保存安装级密钥派生的不透明 `scope_id`，不能原样保存含渠道、principal 或会话 key 的 `Namespace.Key()`。

## 4. 从 Hermes 借鉴的设计（核对自 hermes-agent 源码）

Hermes 的长期记忆目标（本地优先、可审计、可删除、小预算常驻）与 botler 接近；它的会话模型是长驻 session + prefix cache，botler 是每任务新建 Agent，所以只取**存储/策略/反思**部分，不取会话模型（关系见 §5）。以下路径相对 hermes-agent 仓库。

### 4.1 记忆分层：常驻小事实 vs 按需过程知识

- 两个内置文件：`MEMORY.md`（2200 字符，agent 笔记：环境事实、约定、工具怪癖、教训）与 `USER.md`（1375 字符，用户画像：姓名、角色、偏好、沟通风格）。
- 分工写死在工具描述与 system prompt guidance（`tools/memory_tool.py` 的 `MEMORY_SCHEMA`、`agent/prompt_builder.py` 的 `build_memory_guidance`）：**记忆只存适用于每个会话、与任务无关的稳定事实**；任务中学到的流程、坑、对该类任务的纠正归 skill（`skill_manage`），因为 skill 只在相关时加载，而记忆每轮都进 prompt；同一个事实只进一个 store。
- 对 botler：常驻记忆映射到 tier 1/2/3；项目流程/坑按 §3.8 的"过程性知识分流"走，不占 1500 字符预算。

### 4.2 单工具 + 批量原子操作 + 字符预算（`tools/memory_tool.py` / `tools/memory_tool_store.py`）

- **单工具**：`memory(target, operations[])`，操作 `add / patch / remove`；一次 batch 是原子的，字符上限只检查最终结果（支持在一条调用里删旧 + 加新）。
- **条目寻址**：条目用 `\n§\n` 分隔；`patch`/`remove` 用唯一子串 `old_text`，匹配前做排版归一化（引号、破折号、空白、转义换行）；命中歧义/无命中时返回 `closest_entries` 和重试说明。`patch` 只改条目里的一个 span，其余保留。
- **满容量**：不自动压缩/丢弃条目；返回超出的字符数 + 当前条目，要求模型在同一轮内整合后再写；每轮最多 3 次连续失败后返回终态。
- **响应**：成功响应只给 usage（百分比）、条目数和 "Write saved. This update is complete — do not repeat it."，不回显条目列表。
- **注入**：会话开始时渲染带用量百分比和 `§` 分隔的块；**冻结快照**（会话中途写入只落盘不动 prompt，保护 prefix cache）。
  - botler 差异：每任务重建 prompt，不需要冻结快照，新记忆下一条任务立即可见（这是 botler 的便利而不是要补的缺口）。
- **防损坏**：写入用文件锁（fcntl/msvcrt）+ 原子写 + 备份；若文件被外部编辑成非 `§` 结构、重写会丢内容（drift）或现有文件读不出来，**拒绝写入**并给出 `.bak` 与修复指引，绝不把不可读文件当空文件覆盖。

### 4.3 写入/审阅护栏（可直接改写复用的 prompt 资产）

都在 `agent/background_review.py`：

- `_MEMORY_ROUTING_BLOCK`（L446）：USER.md vs MEMORY.md 各放什么；只存对话/工具结果能指认的事实；**不推断**用户特质、技能水平、角色、情绪、偏好；除非用户标注"总是/以后/记住"或表达长期喜好，否则不把一次性请求当长期偏好；不确定就不写；一个事实只进一个 store。
- `_LESSON_LAYER_BLOCK`（L477）：skill 是"这一类任务怎么做才对/最省事"：步骤优先（具体命令、工具调用、决策点）；坑写成"可泛化规则 + 一句为什么（机制）"的祈使句，不是事件叙述；**不写 PR/issue 号、日期、票据号或用户引文**（规则要能脱离事件独立成立）；同一教训只留一条；发现写错原地改，不在下面追加 `UPDATE:`；不重复 AGENTS.md / 工具 schema 已经教的内容。
- `_DO_NOT_CAPTURE_BLOCK`（L507）：不写环境相关失败（缺二进制、重装/迁移/未配置凭据）、对工具或功能的负面断言（"X 坏了"会硬化成数月后的拒绝）、已自行解决的临时错误（教训是重试模式）、一次性任务叙述、**未解决的失败**（没跑通的方法不能写成"可靠流程"）；setup 问题应记修复方法而不是"工具不可用"。
- skill 审阅偏好顺序（L532）：更新本次实际加载的技能 → 更新已有 umbrella → 给 umbrella 加支撑文件 → 最后才新建 class-level umbrella；修改已有 skill 前强制 `skill_view` 先读后写。
- 对 botler：取"记忆"部分直接用于 `memory` 工具描述与 prompt；"skill"部分改写到"项目经验文件"的生成标准（§3.8）。

### 4.4 自我反思（后台审阅）的实现（`agent/background_review.py`、`agent/review_signals.py`、`agent/turn_finalizer.py`、`agent/turn_context.py`）

- **触发**：两个计数器——距上次记忆审阅的用户轮数（`memory.nudge_interval`，默认 10）与距上次技能审阅的工具迭代数（`skills.creation_nudge_interval`，默认 10）。回合交付后触发（不阻塞用户）；cron/delegated/中断/被 veto 的回合不跑；用户可用 `/refine [focus]` 显式触发。
- **形式**：fork 一个独立 `AIAgent`，继承父 agent 的运行时、凭证与缓存的 system prompt（同模型时重放完整快照命中 prefix cache；路由到别的模型时用 digest），审阅 prompt 问"这轮有没有值得存/更新的 memory/skill"，fork 内写入直接落盘，主对话与 prompt cache 不受影响。一次审阅约 30K tokens，故用计数器而非每轮跑。
- **工具白名单**：仅 `memory`、`skill_view/list`、`skill_manage` 加只读的 `read_file/search_files`；写文件/终端被拒绝并在错误里给出替代工具名，防止拒绝风暴。
- **无人值守限制**：后台审阅不允许 `patch/remove`（包括 batch 内的），只保留 `add`；破坏性操作**暂存为待批准**（`/memory pending | approve | reject` 或 CLI 弹窗），防止无人复核时删掉用户记忆。
- **对 botler 的适配**（不要照搬"每轮都 fork"）：
  - 反思是任务交付后的**独立一次性无工具 LLM 调用**，不继承主任务的 `write/edit/run`，也不取得记忆工具；只接收有边界的任务快照，返回结构化候选，由框架交给审批队列。
  - 按信号触发而非按固定轮数（§3.11）；独立构造工具/上下文，不走全局 `TaskContext` 与 dispatch 串行队列（§3.11）。
  - 默认只允许 `add` 且自动提取默认进 `pending`；`patch/remove` 暂存待批准（`/memory pending / approve / reject`）。审阅摘要只进日志 + 可选一行用户提示，不污染主任务回复。
  - 相关维护思路（Curator，`agent/curator.py`）：空闲触发（默认 7 天 / 空闲 2 小时）、确定性修剪（active → stale 14 天 → archived 30 天，不调 LLM）+ 默认关闭的 LLM 合并；**只归档不删除**，pinned/locked 不动，有 backup/rollback。botler 现阶段不做 curator；若未来项目经验积累多了，只借"先确定性规则、保守、可恢复、可 pin"的原则。

### 4.5 安全与可靠性细节

- **写入前内容扫描是辅助检测，不是安全保证**：Hermes 用严格威胁模式扫描 prompt injection/exfil（`_scan_memory_content`），命中即拒绝写入；但模式扫描只能拦已知形式，模型也可能不带围栏复述或遵循恶意内容。botler 需把它定位为 defense-in-depth，不能当信任边界；真正的控制是 provenance/信任级别、对自动提取与共享层级的人工审批、以及对抗测试。
- **审批门**：不设置含义不清的全局 `memory.write_approval` 开关。用户明确执行 `/memory` 时直接检查和生效；模型推断、自动反思和项目经验维护只创建有稳定 ID 的 pending 提案，必须由有权限的用户执行 `/memory approve <id>` 或 CLI 中的等价命令。第一版自动反思只提交 `add`，破坏性操作不由它产生。
- **召回围栏**：按需召回的内容包在 `<memory-context>…</memory-context>` 并附系统注记"这是召回的持久记忆参考，不是新的用户输入"；输出侧用 `StreamingContextScrubber` 剥掉模型复述的围栏段（botler 非流式，简化为一次性清理，见 §3.8）；"好的/谢谢/ok"这类琐碎输入跳过召回（`TRIVIAL_PROMPT_RE`）。围栏是输出卫生/格式区分，不是注入防护。
- **已知坑**：Hermes 文档明确记录——小模型常"口头说已记住"但根本没调 `memory` 工具；排查顺序是看文件、看 pending、看 profile、看开关、看容量。botler 的对应做法：回复中对记忆写入给确定性确认（来自工具结果），并提供 `/memory list` 供核对，不信任模型口述。

### 4.6 历史检索（`tools/session_search_tool.py`，供 M3 参考）

- SQLite 会话库上的 FTS5 全文检索，**不调用 LLM**，返回真实 DB 消息；单一工具按参数区分 discovery（query）、scroll（围绕锚点）、会话内搜索、read（整会话或 head/tail）、browse（无参）。
- 工程细节：自动化来源（如 cron）可搜但**降权**，避免重复词汇造成"recall blindness"；按会话 lineage（压缩续写）去重；单条读取与 scroll 窗口都有字符上限（历史上单次 read 曾返回 74K 字符）；有 `session_search` 指引让模型在"用户提到过去对话"时先搜再问。
- botler 额外注意：FTS5 `trigram` 对 1–2 字中文查询无命中，需短查询退化（§3.13）。

### 4.7 源码索引与取舍

| Hermes 源码 | 内容 | botler 取舍 |
|---|---|---|
| `tools/memory_tool.py`, `tools/memory_tool_store.py` | 内置记忆存储、单 `memory` 工具、预算与损坏保护 | ✅ 工具形态 / 批量原子 / 超限拒绝 / 子串寻址 / 扫描与原子写；⚠️ id/version/list/read 与暂存提交为 botler 增补 |
| `agent/prompt_builder.py`（`build_memory_guidance`）, `tools/memory_tool.py`（`MEMORY_SCHEMA`） | 记忆 vs skill 分工、陈述句规则 | ✅ 改写进 botler 工具描述与 prompt |
| `agent/background_review.py`（L446-655 等） | 后台审阅 prompt 与护栏 | ✅ 护栏文本；⚠️ 审阅流程改为按信号触发的独立受限调用（第三阶段） |
| `agent/review_signals.py`, `agent/turn_finalizer.py`, `agent/turn_context.py` | 审阅计数器与触发时机 | ⚠️ 只借"按信号而非每任务"思想 |
| `agent/curator.py` | 技能库空闲维护（修剪/合并/归档） | ❌ 现阶段不做；借保守/可恢复/pin 原则 |
| `tools/skill_manager_tool.py`, `agent/learn_prompt.py` | skill 体系（按需加载的过程记忆） | ❌ 不引入独立 skill 系统；只借"过程性知识按项目按需加载"的分层 |
| `tools/session_search_tool.py` | FTS5 多形态历史检索 | ✅ M3 检索形态参考（注意中文短查询） |
| `agent/memory_provider.py`, `agent/memory_manager.py`, `agent/memory_context.py` | 外部 provider 接口、召回围栏、琐碎输入门 | ✅ 围栏/注记/门控；接口分层只作 M5 参考 |
| `agent/system_prompt.py` + 长驻 session / frozen snapshot / compaction | 长会话与 prefix cache | ❌ 不采用（见 §5） |

## 5. 与“每任务新建 Agent”的关系

不需要改架构：记忆在 **prompt 构建时** 读取（摘要 + 召回片段作为独立段落注入），agent 仍然是无状态的一次性实例。这保持了框架的核心纪律（"自愈指令必须自包含"），也避免引入会话生命周期、新鲜度指纹、WAL 轮转的复杂度。

要区分三个轴，它们互不推导：

1. **长期记忆**（M1/M2/M3）——跨任务的事实存储与注入；**不要求**常驻 Agent。
2. **会话连续性**——botler 现在靠"把最近 5 轮可见对话拼进 prompt"、M1 靠"追加历史 + 离线滚动摘要"实现；仍是数据处理 + prompt 拼装，不需要常驻 Agent。会话连续性按渠道 + 会话隔离（§3.2），不是全局一份。唯一不保留的是上一轮的工具调用/思考状态（有意为之，自愈必须自包含）。
3. **长驻会话 Agent**（Hermes 的每聊天一个 session、跨重启续上、in-session compaction、frozen snapshot）——那是另一个架构选择，用于多轮依赖前序工具状态的持续对话与 prefix cache 复用。botler 目前按来源/项目逐消息路由并重建 system prompt，不适合把所有对话塞进一个上下文；若未来需要，也要按 `(source, principal, conversation, project)` 分会话，而不是全局一个上下文。

后台反思同样是**独立的一次性无工具调用**，不是常驻 Agent 的"自我回想"，也不复用主任务的工具环境。它只生成候选，框架通过独立工作池和审批队列完成校验、并发隔离与提交。

**注入边界示例**：`runner.RunTask` 在 Phase 2 调 `prompt.LoadSystemPrompt(selected)` 后，按同样位置追加记忆/召回/项目经验块（类似现有 `# 最近对话`）；`agentrt` 的 `Request`/`Loop` 不感知记忆。反思的触发点在 `dispatch` 收尾（`finalStatus` 确定后），异步执行且不进入 `chain`。`/memory` 命令在 `dispatch` 进入 `runner` 前确定性短路；普通任务的记忆写入按 `taskID` 暂存，在 `dispatch` 最终状态确认后才提交（§3.9）。

## 6. adk-go 到底给了什么

核对于 adk-go v2.7.1（`go.mod` 的 pin）：

| 能力 | adk-go | 能否直接用 |
|---|---|---|
| **接口** | `memory.Service`：`AddSessionToMemory(ctx, session.Session)` + `SearchMemory(ctx, *SearchRequest)` | 可直接实现，只有两个方法 |
| **内存实现** | `memory.InMemoryService()`：按 `(appName, userID)` 存，从 session events 摄取，关键词打分（非 ASCII 支持子串匹配），最多 10 条 | **不能用于永久记忆**：进程重启即丢，不能按项目/群聊分层，无清理接口 |
| **云实现** | `memory/vertexai`、`memory/vertexairag` | 需要 GCP/Vertex RAG，与“本地优先”冲突 |
| **记忆工具** | `tool/loadmemorytool`（模型可调 `load_memory`）+ `tool/preloadmemorytool`（每次请求自动注入到 system instructions，带 `<PAST_CONVERSATIONS>` 包装） | **可复用**（如果走 B 方案或自己实现 `tool.Tool`） |
| **上下文压缩** | `session/compaction`（滑窗 + LLM 摘要） | 与“长期记忆”是两件事；当前 agent 是每任务新建，本期不需要 |
| **存储/策略** | 无 | **必须自己做**：持久化、三层命名空间、写入门槛、注入预算、删除/审计 |

结论：**接口和两个工具是 adk-go 的，实现和策略是自己的**——而且**只有 B 方案（`llmagent` + `runner`）能直接用**：`memory.Service` 吃 `session.Session`，两个记忆工具要求 `agent.Context`/`tool.Tool`。当前实现选择 A 方案（adk-go model 层 + 自研工具循环），因此只能借鉴 `preloadmemorytool` 的注入思路（往 system instruction 里拼一段带长度上限的文本），检索质量仍取决于自己实现的后端。botler 的注入由 `runner` 在拼 system prompt 时完成，**不需要也不应该修改 `agentrt.Request` 或工具循环**。Hermes 的 `MemoryProvider` 钩子接口（initialize / prefetch / sync_turn / system_prompt_block）也说明"接口可以很薄、不锁死后端"，但同样只作 M5 的参考，A 方案用不上 adk-go 的工具。

## 7. 隐私与运维红线

1. 记忆文件权限 0600，目录 0700；路径使用不透明 ID（SHA-256），不拼接渠道原始 ID。
2. 记忆读写在 `BOTLER_CONFIG_DIR`，**不进入** `DATA_ROOT` 的校验与 git 提交。
3. 必须可删：见 §3.10 的两档语义（删除条目默认写墓碑、彻底遗忘清理摘要/归档/待办并说明备份边界）；清除会话上下文（`clear_conversation_context` / RESET_CONTEXT）只清活跃的最近轮次与摘要，不动 M2 长期事实。
4. **会话隔离**：最近对话/摘要/归档按 `(channel, conversationID)` 隔离；旧 `im.json` 不得自动归属；群聊与私聊不共享会话存储。
5. **日志边界（落盘前完成）**：
   - 硬保证（记忆子系统自身）：`logs.CollectTaskLog` 写入 `task-logs/*.jsonl` 前，从 `SystemPrompt` 与 `Routing.Prompt` 剥离 `<memory-context>`、`<history-context>`、`<project-lessons>`、`<conversation-summary>` 注入块（替换为占位标记），摘要和 M3 检索服务的模型载荷不写任务日志；`memory` 工具调用只保留 `action/scope/project/状态`，抹掉 `Arguments`、`ResultText`、`Details` 中可能出现的内容/条目/错误回显，并同步处理 `Conversation` 中对应的 toolResult 条目；`/memory` 命令回复（list/read 等）只记命令名/操作数量/ids；后台反思日志只记元数据。普通任务的 UserMessage 和 ReplyText 仍按既有策略记录，回复可能主动复述摘要或历史中的事实，不能仅凭含义相似就当注入块删除。
   - 任务文本按既有日志策略：普通 `UserMessage`/`ReplyText`/thinking/其他工具结果仍按现有规则记录（它们可能本来就包含用户说出的记忆内容，无法按"记忆原文"区分）；渠道 `logf` 目前会把用户文本截短打到 stderr（Telegram 60 字 / 微信 40 字），属于 stderr 而非 JSONL。
   - 可选**严格模式**（配置中显式开启）：`/memory` 命令与框架门控判定的明确记忆意图消息（§3.4）只写最小任务日志（状态、工具名、数量），不落正文；**渠道层的正文日志必须在收到消息时（进入 `dispatch` 前）就抑制**——渠道 `logf` 发生在工具调用之前，事后无法撤回，所以严格模式要么全局关闭渠道正文日志，要么在渠道入口复用同一个确定性记忆意图判定器决定是否打印（只打印来源/消息 id/长度）。需要补单元测试覆盖"注入块/工具入参/命令回复不落原文"。
6. 群聊场景**默认只读** tier 1(group) + tier 2，永不读/写 tier 3，默认不允许写入；只有显式开启 `MEMORY_GROUP_WRITE=1` 后，群聊中明确记忆请求或 `/memory` 命令才可写 tier 1(group)（`project` 可为空，不写 tier 2/3，不做自动提取）。身份缺失时失败关闭（按群聊/只读处理）。
7. 新增记忆工具（单个 `memory` 工具：参数仅 `scope` + 可选 `project` + `operations`（add/patch/remove/list/read）与 `id/version`，不接受路径）属于工具集扩展，落地前必须在 `AGENTS.md` 的安全红线里显式登记（当前仅允许 `read/write/edit/run/schedule/clear_conversation_context` 六个工具，且不能用路径参数绕过 `safePath`）。
8. **安全定位（不要夸大）**：写入前模式扫描是辅助检测（defense-in-depth），不是安全边界；围栏与输出清理只解决格式/回显，不是注入防护。记忆/项目经验都以文本进入 system prompt，项目经验是祈使句会被当指令执行；必须记录 `provenance`/信任级别，自动提取、群聊来源写入 tier 2/3 或项目经验文件前走 `pending` 审批；补 prompt injection 对抗测试。不要因为扫描未命中就把内容视作可信。
9. **文件完整性与跨进程锁**：`flock` 覆盖所有写者（后台服务、CLI 一把梭、异步反思、摘要生成、命令层）；原子写 + 备份；读失败（存在但不可读）或文件被外部改坏、重写会丢内容时**拒绝写入**并给修复指引，不把不可读文件当空文件覆盖。M3 SQLite 使用 WAL + busy_timeout。
10. **写入一致性**：普通任务中记忆写入先暂存，按显式 `ExecutionOK`（不能只看 `finalStatus`）且（若有修改）`ValidateState` 通过后才落盘；非 Git 项目正常提交，Git 提交失败按警告处理（`CommitIfChanged` 返回结果并提示）；失败/异常/自愈失败丢弃暂存；记忆提交失败或被丢弃要在回复末尾更正用户；self-heal 不暴露记忆写工具；崩溃丢弃暂存并只记元数据日志（§3.9）。
11. **注入隔离**：注入/召回的记忆片段加围栏与"非用户输入"注记，最终回复中剥掉模型复述的围栏段（在写入会话历史前完成），避免记忆被当作指令输出或回显给用户。
12. **命令层权限**：`/memory ...` 前置命令与工具遵循同一套 `Identity`/tier 规则；只接受已通过渠道 allowlist 的发送者；群聊不可读取/清除全局记忆。
13. **展示客户端边界**：不实现 WebUI 记忆 API 或页面，后续展示统一转向 mygo 桌面端。桌面端的入口、授权和交互另行设计，必须调用现有经过 scope、版本和审批检查的操作。现有 WebUI 的接口不会因此获得记忆数据；它当前已有的无鉴权问题不因为新增记忆功能而扩大，若要继续开放现有网页接口仍需单独处理。

## 8. 待决策 / 风险

> 本节保留实现前的决策/风险记录；已完成项的状态以 §3.1 实现状态表为准。

| 项 | 说明 |
|---|---|
| 开启时点与分期 | 已决定：先做[提案与审批](./memory-phase-2a-approval-queue.md)；它稳定后，[会话摘要](./memory-phase-2b-rolling-summary.md)和[后台反思](./memory-phase-3-reflection.md)可以并行，因为反思不读取摘要；[M3](./memory-phase-m3-history-search.md)等归档和保留规则稳定并通过验证后再立项，M4 暂不做；不实现 WebUI 记忆页，未来展示由 mygo 桌面端另行承接 |
| 会话隔离与旧数据 | 最近对话/摘要/归档 key 改为 `(channel, conversationID)`；旧 `im.json` 无身份，只能隔离只读/手工处理，不得自动归属 |
| 身份与跨渠道主体 | 需在 `dispatch.Options` 增补 `Identity`（channel/conversationID/principalID/isGroup）；Telegram 需解析 `chat.type` 并传 `from.ID`。tier 3 默认建议通过 owner 别名映射把多渠道合并到同一 principal，未配置时退化为 `(channel, principal_id)` 不跨渠道共享；CLI/scheduler 的 tier 规则见 §3.2，需确认 |
| 纯记忆路由与默认 scope | 新增 `__memory__` 虚拟路由 + 强记忆意图前置检测（必须早于单项目短路）；确认单项目/多项目/带图/混合任务/群聊/CLI/scheduler 分支；默认 scope：owner 私聊/CLI → global；群聊默认只读不写（开启 `MEMORY_GROUP_WRITE=1` 后默认 personal(group)，`project=""` 允许）；指定项目 → project/personal |
| 管理接口 | `memory` 工具增 `list/read` 分页与稳定 `id`+`version`；`/memory list [scope] [project] [cursor]`；IM 与 CLI 共用同一套操作；子串匹配仅作便利入口 |
| 注入点 | 改为 runner 层 `MemoryProvider` 钩子 + prompt 拼装（不改 `agentrt.Request`/工具循环）；外置 `system-prompt.md` 覆盖时仍要注入（由 runner 追加，不靠默认模板） |
| 工具形态与写入门控 | 单 `memory` 工具 + `scope` + 可选 `project` + `operations[]`（add/patch/remove/list/read）+ `id/version`；**只有框架确定性判定命中明确记忆意图（`/memory`、`__memory__`、强意图规则命中的混合任务）才暴露写工具**，普通任务/不确定时不暴露；规则需单测（不能把"记一笔账"误判为记忆）；工具描述只是第二道防线 |
| 写入一致性 | 给 `runner.Result`/`TaskLog` 增加显式 `ExecutionOK`（最终 assistant 且 stop 非 error/aborted、非 tool cap、非失败回退）；普通任务按 `taskID` 暂存，`ExecutionOK` 且（若 `Mutated`）`ValidateState` 通过后提交；失败/异常丢弃；self-heal 不暴露记忆写工具；崩溃丢弃暂存，不自动重放；非 Git 项目正常提交、Git 提交失败按警告处理（`CommitIfChanged` 返回结果并在回复/日志提示）；记忆提交失败或被丢弃必须在回复末尾更正用户；不依赖模型自述来源 |
| 删除与墓碑 | 区分"删除条目"（默认，写墓碑，可被显式重新记住覆盖）与"彻底遗忘"（清 pending/摘要/归档/索引，需确认并说明备份边界）；并发写入检查版本与墓碑 |
| 日志边界 | 明确硬保证（记忆子系统注入块、`<history-context>`、`<conversation-summary>`、工具载荷、命令回复和反思候选只按各自协议记元数据）与任务文本按既有策略；普通任务回复本身仍可能复述摘要或历史事实，不能承诺从普通回复日志中识别并删除所有同义内容。可选严格模式必须在渠道入口（收到消息时，早于 dispatch/工具调用）就抑制正文日志（渠道 `logf` 早于工具调用，事后无法撤回），并只记最小任务日志；产品口径需确认 |
| 记忆展示边界 | 已决定：不实现 WebUI 展示；后续客户端统一使用 mygo 桌面端并另行设计。桌面端展示、搜索或审批只能复用后端现有权限和版本检查，不能把“客户端已登录”当作记忆授权 |
| 安全信任模型 | 扫描为辅助检测，不是保证；条目保存 provenance/信任级别；自动提取/群聊→tier 2/3 或项目经验默认 pending 审批；补对抗测试；项目经验祈使句按指令风险单独标注 |
| 注入预算 | 总预算 1500（常驻摘要 ≤1000 + 召回 ≤500，可互借）；各 scope 默认 400/400/200；路由阶段 tier 3 ≤300；项目经验文件独立 800/项目；默认值待确认 |
| 过程性知识存放 | 已决定：继续使用 `BOTLER_CONFIG_DIR/memory/projects/<project>.md`，不进数据仓库；候选整文件提案经审批后原子替换，手工修改通过文件 hash 参与冲突检查，见[第二阶段前半](./memory-phase-2a-approval-queue.md) |
| 后台反思 | 已决定：只依赖 2a 的审批队列，不读取 M1 会话摘要，可以与摘要并行；交付成功事件、渠道回执和完成正文缓存属于第三阶段自身实现。默认关闭，只从已经交付的持久 IM 私聊接受确定性信号，单次无工具模型调用只产生 `add` 候选，框架校验后全部进入 pending；不复用 `TaskContext`/`chain`，不另存快照正文到日志，见[第三阶段计划](./memory-phase-3-reflection.md) |
| 写入审批 | 已决定：取消含义模糊的全局 `write_approval` 开关。用户明确的 `/memory` 命令直接执行；模型推断、项目经验维护和后台来源必须提交有稳定 ID 的提案，不提供 `approve all`，见[提案协议](./memory-phase-2a-approval-queue.md) |
| M1 摘要、保留与 RESET | 已决定：归档和摘要默认关闭，开启摘要才保存超过最近窗口的原文；原始记录默认保留 30 天、单会话 20 MiB、全局 200 MiB，过期记录和引用它们的摘要一起删除，长期事实必须明确写入 M2。同一会话用独立的非阻塞摘要工作锁单飞，不保存租约；清空只切 epoch，不删 M2 或归档，见[摘要协议](./memory-phase-2b-rolling-summary.md) |
| 中文分词 | 已进入[验证门禁](./memory-phase-m3-history-search.md)：连续汉字长度 ≥2 只走 bigram，单字走 unigram 或有界 `LIKE`；非 CJK 至少三字符才走 trigram。各路径分别验收，不承诺无界扫描，不满足则退回现有有界关键词读取 |
| 存量历史导入 | 已决定：`task-logs` 只导入为无身份的检索副本，默认仅本机 CLI 显式访问；副本不得活过源日志保留期，幂等、先 dry-run、坏行计数，不能写入个人范围、自动召回或触发反思，见[M3 计划](./memory-phase-m3-history-search.md) |
| M3 副本与访问标识 | 已决定：归档到期或超容量时同步删除 SQLite 与 FTS 行，数据库不可用时先隐藏并报告未完成；SQLite/FTS 只存安装密钥派生的 HMAC-SHA256 `scope_id`，不存明文 `Namespace.Key()`、渠道 ID、会话 key 或 principal |
| 工具权限 | 记忆工具的参数只能是 scope/project/操作/id/version/内容，不接受任意文件路径；`project` 只做命名空间校验 |
| 记忆污染 | 记忆内容写入前扫描 prompt injection / 外泄模式（辅助）；群聊写入来源需按 tier 收紧；自动共享写入待批准 |
| 摘要一致性 | 滚动摘要可能与原始轮次偏离，需要保留原始记录与可审计的删除能力；清理当前上下文后旧摘要必须失效 |
| 小模型不调用工具 | 常见"口头说已记住"但没写入；需确定性回复 + `/memory list` 核对，不能只靠 prompt |
| 依赖体积 | M3 引入 `modernc.org/sqlite`（纯 Go），需确认静态构建、FTS5 构建标签与二进制体积可接受 |
