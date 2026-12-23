# Botler 桌面端应用设计

状态：拟实施的设计基线。

桌面端是一个使用 MyGo 实现的原生 Botler 客户端。同一个应用可以运行
Botler 后端、连接另一台机器上的 Botler 后端，也可以在不运行 Botler
后端的情况下独立使用部分本地能力。应用还集成了本地编码 Agent CLI，并
可以查看汇总到 `botler-home` 的静态页面。

本文定义产品边界和整体系统形态，不是实现级 API 规范。

## 相关源码

本地评审时可参考以下路径：

- MyGo 框架源码（相对 `botler-agent` 根目录）：`../mygo`
- MyGo 原生 UI：`../mygo/ui`
- MyGo Markdown 流式对话示例：
  `../mygo/examples/markdown-chat`
- MyGo 原生页面与 WebView 组合示例：
  `../mygo/examples/embed-webview`
- MyGo 终端相关实现：
  `../mygo/examples/terminal`
- Botler 后端入口：`cmd/botler`
- Botler 会话归档：`internal/conversation`
- Botler 历史索引：`internal/history`
- Botler 运行时与流式适配：`internal/agentrt`
- Botler 调度入口：`internal/dispatch`
- 当前 WebUI 后端能力参考：`internal/webui`
- `botler-home` 源码（相对 `botler-agent` 根目录）：`../botler-home`
- `botler-home` 项目清单与页面构建：
  `../botler-home/projects.json`、`../botler-home/tools/build.py`

具体的原生 UI 实现方案（视觉 token、布局修复、组件结构与实施顺序）见
[`desktop-ui-implementation.md`](./desktop-ui-implementation.md)。

## 目标

- 用桌面端原生页面替换当前的本地 WebUI。
- 提供一条持续的统一时间轴，按时间加载桌面、Telegram 和微信等个人渠道
  已归档的对话，而不是分别显示多个渠道历史或会话列表。
- 将 Botler 后端的 LLM 回复以流式方式推送给桌面客户端。
- v1 同时支持 Docker 托管后端和用于开发/本地运行的最小 App helper；
  后续再补充 helper 打包、开机启动和完整生命周期管理。
- 另一台电脑上的桌面端可以作为纯客户端，通过内嵌 Tailscale 节点访问
  家里的后端。
- Botler 数据始终以后端为权威来源。客户端只缓存少量本地消息，用于
  离线浏览。
- 在应用内启动 Codex、Claude Code 或类似 CLI，使用当前电脑上的文件、
  登录状态和模型额度。
- 在应用内浏览 `botler-home` 看板，不重新实现这些页面的 HTML 或
  JavaScript。

## 非目标

- 部署额外的云端中继或托管式 Botler 服务。
- 通用客户端/服务端数据同步，或内建 Syncthing 同步引擎。
- 离线写入后在用户无感知的情况下自动回放给后端。
- 应用级账号、角色或 RBAC。个人部署只通过 Tailscale `WhoIs` 确认
  owner 身份，不建立账号系统。
- 在桌面端保存或恢复 Codex/Claude Code 会话。
- 将任意的 `botler-home` 页面重写为固定的原生组件结构。
- 用一个 Botler 后端服务多个用户。第二个用户应使用独立后端，并建立
  独立的 tailnet 边界。
- 替换 Botler 现有的数据工具、记忆、调度器或渠道行为。

## 总体架构

```text
家里的 Mac
├─ MyGo 应用（本地客户端）
│  ├─ MyGo 原生 UI
│  ├─ loopback 客户端
│  ├─ 本地客户端缓存
│  ├─ 本地 botler-home 查看器
│  └─ 本地编码 Agent 启动器
│
└─ Botler 后端（v1：Docker 或最小 App helper；后续补充打包与开机启动）
   ├─ IM 渠道
   ├─ runner / tools / memory / scheduler
   ├─ 会话归档、历史索引与搜索
   ├─ 本地服务 API 和事件流
   └─ 可选 tsnet 节点，例如 botler-me

远程 Mac
└─ MyGo 应用（纯客户端 profile）
   ├─ MyGo 原生 UI
   ├─ 本地客户端缓存
   ├─ 本地 botler-home 副本
   ├─ 本地编码 Agent 启动器
   └─ tsnet 节点（远程访问必需）
      └─ 通过 tailnet 连接 botler-me
```

系统中有两条相互独立的能力链路：

1. **Botler 链路**：对话、历史、调度、活动、日志和设置。这些页面通过
   本地或远程 Botler 后端工作。
2. **本地链路**：编码 Agent 终端、同步后的数据目录和 `botler-home`
   页面。这些功能直接使用当前机器，不依赖 Botler 后端或 Tailscale。

后端仍然是唯一持有 Botler 配置、IM 凭据、模型供应商 API key、调度器
状态、记忆、工具和会话归档的组件。

## 运行模式

桌面端把“后端在哪里”和“用什么网络连接”拆成两个独立设置，避免把
Tailscale 误认为一种角色。

### 后端角色

Settings 中显式选择后端角色：

- **本 App 运行后端**：App 启动 Botler helper，同时作为本地客户端连接
  它。该角色可以独立用于开发测试，不要求 Tailscale。
- **连接已有后端**：App 不启动 helper。它只连接同一台机器上的 loopback
  后端（Docker 或本地 helper），或连接家里的 Botler `tsnet` 节点。
  远程连接必须通过 Tailscale；不存在任意 URL 或 `IP:port` 直连入口。

因此，“运行后端”的是后端进程；Docker 模式下 App 仍然是客户端，Docker
才是服务器角色。只有“本 App 运行后端”模式让同一个 App 同时承担后端
和客户端角色。

常见组合：

| 场景 | Desktop role | 后端位置 | 连接方式 |
|---|---|---|---|
| 公司使用 | `Pure client` | 家里的 Botler | 通过 `tsnet` 连接；必须配置 Tailscale |
| 家里 Docker | `Server · Backend on this computer (Docker / CLI)` | 本机 Docker / CLI | loopback `127.0.0.1:port`；Tailscale 在 Docker 内配置 |
| 家里 App 后端 | `Server · Run backend in this app` | 本地 helper | 直接使用本机 loopback；Tailscale 可选（本页配置） |
| 本地开发测试 | `Server · Run backend in this app` | 本地 helper | loopback；完全不启用 Tailscale |

“离线”和“重连中”是选定后端后的连接状态，不是角色或部署模式。后端
不可达时，对话发送禁用，最近缓存、`botler-home` 和本地编码 Agent
仍然可用。

### 后端所有权

后端角色由用户在 Settings 中显式选择，应用不通过扫描 Docker 或其他
进程推断角色。

- `Server · Backend on this computer (Docker / CLI)`：App 只使用本机 loopback
  端点，不尝试启动 helper，也不配置 Tailscale。
- `Server · Run backend in this app`：helper 使用配置目录下的单实例 lock 文件，
  通过本地端点探活，避免同一 profile 重复启动；Tailscale 暴露在 App 内配置。
- `Pure client`：App 不运行后端，只通过内嵌 `tsnet` 节点连接远程后端。
- 从一种角色切换到另一种角色前，由用户按部署步骤停止当前后端，再启动
  新的后端。切换不自动执行 `docker stop` 或杀死进程。

App 后端 helper 的生命周期独立于 UI 窗口。关闭聊天窗口不能停止 IM
渠道或定时任务。v1 的最小 helper 只要求手动启动和停止；登录后启动和
后台持续运行在阶段 6 提供。连接 Docker 时则由 Docker 自己管理后端
生命周期。

后端需要 Mac 保持唤醒。应用可以提示睡眠设置和当前状态，但不应在用户
不知情的情况下修改系统电源策略。两种后端来源复用相同的
`DATA_ROOT`、`BOTLER_CONFIG_DIR`、调度任务和渠道配置。

## Tailscale 传输

Tailscale 不决定后端角色。同一台机器上的 App 与后端通过 loopback
通信，不需要 Tailscale；跨机器访问家里的 Botler 时必须使用内嵌
`tsnet`，不存在 URL 或 `IP:port` 直连入口。后端和远程客户端都不安装
系统 Tailscale，也不需要系统 VPN 扩展。

- 家里后端是独立的 tailnet 设备，例如 `botler-me`。
- 远程客户端是加入同一 tailnet 的另一个节点。
- 首次连接使用 Tailscale 的交互式授权 URL，或在 Tailscale 管理界面
  生成 auth key。
- 节点状态保存在本地，后续启动会自动重新连接。
- 无人值守的后端可以使用已保存的节点状态，也可以使用 auth key 完成
  首次注册。

Settings 中的 Tailscale 页面按 Desktop role 自适应：

- `Server · Run backend in this app`：可以开启 `Expose via Tailscale`，配置节点名
  和 Owner login，显示 Tailscale 登录链接/状态，并生成一个可复制的客户端连接
  链接，包含后端节点的 MagicDNS 地址和端口。链接不包含 bearer token，也不作为
  远程鉴权凭据。
- `Server · Backend on this computer (Docker / CLI)`：Tailscale 配置区被禁用，
  只显示提示和 Docker 环境变量模板；远程暴露需要在 Docker 容器内配置
  `DESKTOP_TSNET_*`。本机测试只走 loopback，并显示实际连接的 runtime URL。
- `Pure client`：必须配置 Tailscale，填写 Client node name 和 Server endpoint，
  在 Tailscale 页完成节点授权和连接测试；测试结果会显示实际连接的 MagicDNS
  地址和端口。
- 客户端连接链接只用于传递连接配置，不会授予 tailnet 成员身份。客户端
  节点仍要独立登录/注册，并由服务端通过 `WhoIs` 确认 owner 身份。

同一个 HTTP API 只通过两个 listener 暴露：

1. **本地 listener**：宿主机只通过 `127.0.0.1` 访问的 HTTP listener。
   App 托管后端可以使用随机端口；Docker 后端使用配置好的宿主机
   loopback 端口。启动时生成 bearer token，并把端口和 token 写入配置
   目录下的 owner-only 运行时文件，供本地 App 读取。该传输是普通
   loopback HTTP，不额外提供 TLS。v1 不实现 Unix socket 作为第二套
   本地传输。
2. **远程 listener**：由 `tsnet` 创建。连接由 Tailscale/WireGuard 在
   传输层加密，应用层仍使用同一个 HTTP 协议。

Docker 模式下，容器内的 API listener 需要绑定到容器网卡的
`0.0.0.0:<container-port>`，宿主机端口映射只发布到
`127.0.0.1:<host-port>:<container-port>`，不能发布到宿主机
`0.0.0.0`。`BOTLER_CONFIG_DIR` 必须挂载到容器，使宿主 App 能读取
包含 loopback 端口和 bearer token 的运行时文件，同时让 `tsnet` 节点
状态在容器重建后保留。首次授权可以通过环境变量或只读 auth key 文件
完成；完成注册后复用持久化节点状态，不在每次启动时重新登录。

Tailnet 成员身份本身不足以授权任意节点访问，因为同一 tailnet 中可能
存在其他设备。远程 listener 在请求进入时通过 `tsnet` 的 `WhoIs`
检查对端身份，只允许配置中指定的 owner login。没有 owner 身份的
tagged device 默认拒绝。该检查不是 RBAC，也不引入应用账号；它只
补齐“确实是自己设备”这一道授权条件。

本地客户端不使用 Tailscale，也不做 peer 身份检查；它只使用配置好的
loopback listener 和本地 token。第二个用户仍必须使用独立后端和独立
tailnet 边界。
共享机器级 tailnet 节点不属于本设计的范围。

## 对话模型

Botler 每收到一条消息都会创建新的 Agent，并注入所选记忆和最近上下文。
因此，桌面 UI 不人为引入后端并不存在的会话生命周期：不提供
`New Chat`，也不展示会话列表。

桌面 Chat 是一条统一时间轴，直接按时间展示仍保留在服务端会话归档中的
个人渠道消息：

- Telegram、微信和桌面消息都来自同一台家里的 Botler 后端，按时间顺序
  加载到同一条时间轴中，不按渠道拆成不同历史页。
- 每条记录保留来源渠道、时间、项目、任务 ID 和状态等元数据，用于
  展示；不再在 UI 层做渠道隔离。
- 消息回复仍按发起位置处理：桌面消息的回复流式返回当前 App，Telegram
  和微信消息继续由各自渠道发送最终回复。加载到桌面时间轴的历史消息
  只用于展示，不会再次投递。
- 时间轴展示不改变模型上下文规则。Botler 是否把某条历史注入 prompt
  继续由现有 recent context、记忆、`history` 工具和
  `HISTORY_AUTO_RECALL` 配置决定；没有新增一套桌面专用记忆。

因此，昨天在微信中说过的内容可以在 App 时间轴中查看，也可以通过
全局历史索引搜索和召回。统一的是服务端数据和展示视图，不是新的跨渠道
记忆系统。

时间轴由服务端分页返回。首屏加载最新一页，向上滚动时使用
`(created_at, record_id)` 组成的稳定 before cursor 加载更早记录；
该游标只用于历史查询，不用于流式事件续订。客户端可以保留最近加载的
200 条文本作为离线缓存。

### 搜索与历史

不新建第二套消息表或专用消息数据库。继续使用现有组件：

- `internal/conversation` 的已提交会话归档仍是用户可见轮次的权威源。
  在归档记录中补充 `task_id`、`source`、`project` 和 `status` 等必要
  元数据即可。
- `internal/history` 的全局 SQLite/FTS 继续作为可重建的派生索引。桌面
  Search 查询这份索引，不直接维护另一份全文索引。
- 任务日志继续用于执行诊断和用量统计，不作为聊天记录源。

桌面部署必须显式满足两个现有配置前提：

- `CONVERSATION_ARCHIVE_ENABLED=1`。该配置默认关闭；关闭时不会为新的
  桌面、Telegram 或微信轮次生成会话归档，时间轴也就没有新记录可加载。
- `HISTORY_SEARCH_ENABLED=1`。该配置默认关闭；关闭时桌面 Search 页面
  显示为未启用，不自行创建或维护第二套 FTS。`HISTORY_AUTO_RECALL`
  仍由用户独立选择是否开启。

v1 不修改现有归档保留策略。默认保留 30 天，session 上限 20 MB，归档
总量上限 200 MB；部署可以显式调大这些配置，但本方案不新增“永久保留”
模式。

时间轴直接读取归档，归档记录被清理后不再返回。Search 读取派生索引，
因此接受维护滞后：已过期记录在归档清理后、下一次历史索引维护或重建前
仍可能被 Search 返回；维护完成后应从 Search 消失。v1 不增加逐次查询
归档存在性同步过滤。

`Search` v1 只支持关键词和日期范围，不提供项目、来源或状态过滤器，
也不要求将结果定位回 Chat 时间轴。全局历史索引包含 Telegram、微信和
桌面记录，因此同一批归档可以在时间轴和 Search 中被找到。

## 流式回复

客户端不会直接调用模型供应商，也不会接收模型供应商的 API key。
模型请求始终由 Botler 后端发出。

### 远程客户端链路

```text
远程桌面 UI
  -> tsnet 服务流
  -> 家里的 Botler 后端
  -> 模型供应商 API
  -> 流式返回的模型响应
  -> Botler 任务事件
  -> tsnet 服务流
  -> 远程桌面 UI
```

### 本地客户端链路

```text
本地桌面 UI
  -> loopback HTTP
  -> 本地 Botler 后端
  -> 模型供应商 API
  -> 流式返回的模型响应
  -> Botler 任务事件
  -> 本地桌面 UI
```

提交对话后返回一个任务 ID。长连接 HTTP 流，例如 SSE，v1 只需要：

```text
text.delta
turn.completed
turn.failed
```

任务完成时，最终 Assistant 消息会持久化。token delta 只是临时展示
事件。如果客户端断线，不做事件游标续订，而是根据任务 ID 直接获取最终
结果。工具进度事件以后需要时再加入。

桌面 API 提供 `CancelTask(task_id)`。调用后后端取消该任务的执行
context，模型请求和后续工具调用停止。当前流以带
`reason=cancelled` 的 `turn.failed` 结束，客户端显示为“已取消”而不是
普通错误。已经显示的 partial text 可以留在当前界面并标记为取消，但不会
保存为已完成的 Assistant 归档轮次；task log 记录取消结果。

模型供应商适配器已经在接收流式响应，但当前运行时会先把这些响应聚合
成一条完整的 Assistant 消息，再返回给工具循环。因此，需要扩展运行时
接口、工具循环、runner 和 dispatch 路径，使其能够发布流式事件。现有
IM 渠道可以继续只消费最终结果。

隐藏推理内容和冗长的工具输出默认不进入回复主界面。

## 原生桌面界面

应用的窗口外壳和所有页面都使用 MyGo 原生 UI 组件重新设计与实现。不能
使用旧 WebUI 的 DOM、CSS、页面结构或视觉布局作为新界面的模板；旧
WebUI 只用于确认后端已有功能，不用于决定新 UI 的组织方式。界面跟随
系统浅色或深色外观，并遵循原生字体、菜单、窗口行为和键盘快捷键。

界面采用紧凑、低层级的视觉语言，参考 Raycast 这类命令优先工具的
气质，但不复制其品牌样式或启动器外壳；具体视觉规范在 UI 设计阶段
确定，不写入本架构文档。

### 窗口与布局

第一版只包含两类独立窗口：一个主应用窗口和一个原生设置窗口。Chat、
Schedules、Search、Data、Activity 都切换主窗口的主内容区域，不各自
创建新窗口。编码 Agent 终端作为主内容区的临时标签页打开，不启动
Terminal.app，也不创建独立终端窗口。

主窗口默认尺寸为 `1180 x 780`。界面不使用固定像素画布；主要区域使用
MyGo 的 flex/grid 布局随窗口伸缩。

```text
┌──────────────────────────────────────────────────────────────┐
│ ● ● ●   Botler · Home                  Run Agent    Cmd-K   │
├──────────────────┬───────────────────────────────────────────┤
│ Chat             │ Page title                        Actions │
│ Schedules        │ ───────────────────────────────────────── │
│ Search           │                                           │
│ Data             │                                           │
│ Activity         │            主内容区域                      │
│ Settings         │                                           │
│                  │                                           │
│                  │                                           │
│ App backend      │                                           │
└──────────────────┴───────────────────────────────────────────┘
```

布局规则：

- 窗口标题栏与工具栏一体化，左侧为 macOS 窗口控制按钮。
- 侧栏可以折叠为图标导航栏。
- 主内容区域填满剩余空间；进入 Chat 后，正文列限制在适合阅读的宽度
  内并水平居中。
- 不设常驻 Inspector。v1 没有足够明确的功能支撑独立检查器面板。
- 页面顶部工具栏左侧放标题，右侧放常用操作；次要操作收入 `…` 菜单。
- 底部不再叠加全局工具栏。输入框、终端或页面控件位于各自的模块内部。
- 窗口尺寸、侧栏宽度和折叠状态保存在客户端配置中；重新打开应用时
  恢复上次状态。

#### Chat 布局

- 顶部区域显示当前标题、项目和模型，不放新建会话按钮。
- 消息列表是主滚动区域，正文列限制在适合阅读的宽度内。
- 用户消息右对齐或使用紧凑卡片，Assistant 回复直接作为文档流显示。
- Composer 固定在内容区域底部，宽度与正文列一致，并与窗口边缘保持
  安全间距。
- Composer 多行增长；附件预览在文本输入区上方换行排列。
- 后端离线时，Composer 保持可见但禁用发送，并在同一区域显示原因和
  重试入口，不弹出阻塞对话框。

#### 管理页面布局

- Schedules、Search、Data 和 Activity 使用同一套“侧栏 + 页面工具栏 +
  内容区”结构，不沿用旧 WebUI 的标签页和表格布局。
- 列表类页面在宽屏下采用“列表 + 详情”双栏；窄屏下先显示列表，点击
  后进入详情。
- 工具栏只放页面级主要操作，例如 `New schedule`、搜索框或刷新。
- 删除、清理等低频率或破坏性操作放入 `…` 菜单，并与主要操作分开。

#### Data 与终端布局

- `Data` 首页使用响应式原生卡片网格。
- 打开项目页面后，主内容区顶部保留原生工具栏，其余空间全部留给
  `ui.WebView`，不额外添加侧栏和内嵌导航。
- `Run Agent` 打开的终端标签占据整个主内容区；其顶部显示返回 Chat、
  Agent 名称、工作目录和停止操作。

#### Settings 窗口

设置窗口左侧为设置分类列表，右侧为设置内容；它不嵌入主窗口，也不使用
旧 WebUI 的页面结构。

### 导航

```text
Chat
Schedules
Search
Data
Settings
Activity
────────
后端状态
```

`Search` 支持关键词和日期范围。在线时查询服务端全局历史索引；离线时
只在这台客户端保留的最近文本消息中做关键词匹配。

侧栏底部显示以下状态之一：

- `App backend`
- `External backend`
- `Offline`

只有后端不可达时才显示额外的提示条。

### 对话

- 只有一条持续的时间轴，以日期分隔。
- 用户消息使用简洁的表面卡片。
- Assistant 回复按文档形式渲染，不使用聊天气泡。
- 原生渲染 Markdown、代码块、表格、数学公式、图片和文件。
- 附件发送前显示预览。
- 多张图片和文字作为同一个 turn 提交。
- 输入框显示项目和模型上下文 chip。
- `Enter` 发送，`Shift+Enter` 换行，`Escape` 停止当前任务。
- 只有当用户本来就位于列表底部时，流式输出才自动跟随。

### 命令面板

`Cmd-K` 在 v1 只用于导航和页面切换：

- 打开 Search、Data、Schedules 或 Activity；
- 打开最近使用的 Data 项目；
- 返回 Chat。

搜索和启动本地编码 Agent 分别使用各自的入口，不放进命令面板。

### 设置

设置使用单独的原生窗口，通过 `Cmd-,` 打开。设置包含：

- 后端角色：`Run backend in this app` 或 `Connect to existing backend`；
- 选择“运行后端”时：启动/停止、Tailscale 暴露开关和
  `Copy client connection link`；开机启动在阶段 6 提供；
- 选择“连接后端”时：本机 loopback 后端或 Tailscale 服务器节点、
  `Test connection`、Tailscale 连接开关、节点名或导入连接链接；
- Tailscale 登录、节点名和连接状态；
- `DATA_ROOT`、`BOTLER_CONFIG_DIR` 和 `BOTLER_HOME_DIR`；
- 模型和供应商；
- 系统提示词和备份；
- 渠道配置和微信配对；
- 调度器与监控状态；
- 本地编码 Agent 可执行文件设置；
- `Clear cache`。

### 主窗口管理页面

- **Schedules**：列表、编辑器、下次执行预览、启用开关和运行历史。
- **Activity**：任务运行、日志详情、清理、token 用量和健康状态。
- **受设置控制的渠道**：当前 Go 分支已经实现的微信和 Telegram 仍属于
  后端能力。飞书尚未在 Go 分支实现，不列入 v1 UI。

## `botler-home` 集成

`botler-home` 是一个静态站点，其项目都是独立、自包含的 HTML 应用。
项目清单是 `projects.json`，页面位于
`<project>/index.html`。

桌面端只对这一部分开放一个范围很窄的网页内容例外：

- 应用外壳、导航、`Data` 首页和项目卡片都使用 MyGo 原生 UI。
- 只有打开某个 `botler-home` 项目时，内容区域使用内嵌的 `ui.WebView`。
- WebView 只是原生窗口中的一个内容组件，不是整个应用外壳。

原生 `Data` 页面读取 `BOTLER_HOME_DIR/projects.json` 并渲染项目卡片。
选择项目后，在内容视图上方显示原生工具栏，包含返回、项目名称、刷新
以及“在系统浏览器打开”的更多菜单操作。

加载方式先验证 MyGo WebView 能否直接在受控目录权限下加载
`file://` 页面。若能满足模块脚本、相对资源和页面内跳转，则不启动
HTTP 服务。若 WebView 的 `file://` 权限模型不满足，再由桌面端 Go
进程使用标准库 `http.FileServer` 启动临时 loopback 服务；不引入
Python 或 `serve.sh`。

不在 `botler-home` 增加 `embed=1` 分支或其他桌面端专用改动。桌面端
通过 WebView 的 CSS/JS 注入隐藏已注入的 `#botler-nav-host`。如果
MyGo 暂不支持在文档加载前注入，则由桌面端点对点的 loopback 文件
处理器补充隐藏样式；`botler-home` 本身仍保持不变。

页面按需加载，一次只打开一个。应用使用当前机器上的本地目录：

- 在家里，使用家里的副本；
- 在远程电脑上，使用同步到该电脑的副本。

该功能不通过 Botler 后端、Tailscale 或桌面端消息缓存。项目清单中的
外部 `url` 项会在系统浏览器中打开。

## 本地编码 Agent 启动器

应用可以在不打开 Terminal.app 的情况下启动本地 Codex、Claude Code
或配置好的编码 Agent。它是由用户主动触发的本地进程，不是 Botler 的
工具。

它与 Botler 后端和 Tailscale 完全独立：

- 在家里的 Mac 上启动时，使用这台 Mac 的 CLI、登录状态和模型额度；
- 在远程 Mac 上启动时，使用那台 Mac 的 CLI、登录状态和模型额度；
- 两台机器上的运行彼此没有任何关联。

从工具栏的 `Run Agent` 按钮打开启动器。它从当前机器的登录 shell
解析 PATH，并以 PTY 方式启动：

- 工作目录设置为 `DATA_ROOT`；
- 环境变量中包含 `DATA_ROOT` 和 `BOTLER_CONFIG_DIR`；
- 启动上下文只提供这两个路径，不扫描或输出目录内容。

进程在应用内的原生终端标签页中运行。关闭标签页即结束进程。进程退出
后，标签页显示最终输出，用户可以关闭或再次运行。

这些进程没有已保存会话列表、恢复功能、后台服务或历史记录。启动器
不会把它们的输出解析为 Botler 消息，也不会加入 Botler 对话历史。

由于该进程以当前操作系统用户身份运行，它不受 Botler 工具路径白名单
限制。这是有意设计的本地用户功能，与 Botler 的 Agent 工具集分离。

PTY 库选择、终端仿真组件和不同平台的具体实现放入独立实现说明。该
功能作为独立阶段实施，不阻塞 Botler 核心桌面功能。

## 离线缓存与搜索

后端始终是权威数据源。客户端缓存只保存最近从服务端时间轴加载过的
少量文本消息，作为断线时的浏览和关键词搜索回退。

v1 只做简单客户端缓存：

- 保存这台客户端最近加载的 200 条文本消息，包括不同渠道的用户消息和
  已完成回复；
- 不缓存附件；
- 不设按天保留、容量档位或独立全文索引；
- 设置中只提供 `Clear cache`。

行为：

- 在线搜索始终查询后端，忽略本地搜索结果；
- 离线时浏览最近 200 条消息，并对它们做简单关键词匹配；
- 重新连接后自动切回后端搜索；
- 缓存记录永远不会覆盖后端数据；
- 离线时发送按钮禁用，输入框内容只保留为当前草稿，不进入发送队列；
- 进行中的任务以后端为准，客户端可以在重新连接后获取最终结果。

客户端不会复制全部服务端历史，也不依赖 Syncthing。`DATA_ROOT`、
`.botler-agent` 和 `botler-home` 的文件同步仍由用户控制的外部机制
负责，仅供本地工具使用。

## WebUI 功能替换

这里的“替换”只表示用桌面端功能覆盖现有 WebUI 的后端能力，不表示
沿用 WebUI 的页面设计。所有原生页面必须使用 MyGo 组件重新设计信息
结构、布局、交互和视觉，不能以旧 WebUI 的 DOM、CSS 或截图作为模板，
也不能把旧 HTML 页面嵌入应用作为过渡页面。

实现顺序统一放在本文后面的“实施阶段”中，不在这里维护第二份优先级
列表。后续 WebUI 管理功能同样使用 MyGo 组件重新设计。桌面端 Go 进程
通过 loopback 或 tsnet 调用后端。不增加应用登录或 RBAC。在原生功能
完全覆盖之前，旧 WebUI 可以作为兼容入口保留，但桌面端不依赖它。

## 组件边界

### Botler 后端新增能力

- 通过 loopback listener 和 `tsnet` listener 暴露的桌面服务 API。
- 使用与其他渠道相同的 dispatch、工具、记忆和调度行为的桌面消息入口。
- 增加 `desktop` 来源标识，用于回复路由和日志记录；统一时间轴不因
  来源不同过滤记录。
- 扩展会话归档元数据，并继续从归档派生 `history.sqlite`。
- `text.delta`、`turn.completed`、`turn.failed` 任务事件。
- `CancelTask(task_id)` 控制接口；取消结果通过 `turn.failed` 返回。
- 运行时对文本 delta 的支持。
- 带单实例所有权检查的后端 helper 模式；开机启动在阶段 6 提供。
- 将 WebUI 操作提取为服务层。

### 桌面端应用

- 原生外壳与导航。
- 后端 supervisor、loopback token 以及本地/远程连接管理。
- 内嵌 `tsnet` 客户端。
- 原生流式对话和时间轴 UI。
- 本地缓存以及在线/离线搜索切换。
- 按 MyGo 组件重新设计、覆盖 WebUI 后端能力的原生管理页面，不沿用
  旧 WebUI 的布局。
- 用于 `botler-home` 的内嵌 WebView；仅在 `file://` 不满足需求时增加
  loopback 静态服务器。
- 原生 PTY 终端与本地编码 Agent 启动器。

## 实施阶段

### 阶段 1：后端基础

- 从当前 WebUI 操作中提取桌面服务层。
- 扩展 `internal/conversation` 归档元数据；继续由 `internal/history`
  生成派生索引。
- 增加 `text.delta`、`turn.completed`、`turn.failed` 和文本流式运行时
  支持。
- 增加 `CancelTask(task_id)` 和取消结果处理。
- 增加带本地 token 的 loopback listener，以及带 `WhoIs` owner 检查的
  `tsnet` listener。
- 增加最小 App helper 启动模式，支持启动/停止、loopback 和单实例 lock，
  便于本地开发直接运行自带后端的 App，不要求 Tailscale。

### 阶段 2：原生客户端

- 构建 MyGo 主窗口和侧栏。
- 实现单时间轴对话和输入框。
- 实现流式回复、附件和停止。
- 实现远程客户端断线重连，并按任务 ID 获取最终结果。
- 实现 Search 的关键词/日期搜索，以及最近 200 条文本的离线回退。
- 实现后端状态、Tailscale 配置以及客户端/服务端 profile。

### 阶段 3：核心原生模块

- 用 MyGo 原生组件重新设计并实现 Schedules。
- 用 MyGo 原生组件重新设计并实现核心 Settings 页面。
- 用 MyGo 原生组件重新设计并实现 Data 首页和 `botler-home` 内容查看。

### 阶段 4：本地编码 Agent

- 将 Codex/Claude Code 启动器作为独立模块实现，不阻塞 Botler 核心。
- 完成 PTY 实现、原生终端标签页和路径上下文注入。
- 另写实现说明确定 PTY/终端库及平台差异。

### 阶段 5：其余管理功能

- 使用 MyGo 组件实现 Activity、任务日志和清理。
- 实现 token 用量和模型统计。
- 实现系统提示词编辑、备份恢复和微信配对。
- 实现完整渠道、调度器和监控状态页面。
- 关闭旧 WebUI 的桌面端依赖；旧 WebUI 是否继续保留由部署配置决定。

### 阶段 6：App 托管后端

- 将后端 helper 与桌面端一起打包。
- 增加登录后启动和后台生命周期管理。
- 增加 Docker 后端与 App 后端之间的显式模式切换；切换前由用户停止
  当前后端。

## 验收场景

1. “本 App 运行后端”可以在完全不启用 Tailscale 的情况下启动 helper，
   供本机客户端通过 loopback 使用；启动前获取单实例 lock 并探测本地
   端点，重复启动被拒绝。“连接已有后端”只使用本机 loopback 或已授权
   的 `tsnet` 节点，不启动 helper。
2. 远程客户端通过 `tsnet` 连接，只有配置的 owner 身份可以访问并接收
   流式回复；连接中断后可以按任务 ID 获取最终结果。
3. 开启归档与历史搜索且记录仍在保留期内时，Telegram、微信和桌面消息
   按时间出现在同一条 Chat 时间轴中；昨天在微信中说过的话可以在 App
   中查看和搜索，新回复仍投递到发起位置。
4. Chat、Schedules、Search、Settings 和 Data 均可通过 MyGo 原生页面
   使用，不依赖旧 WebUI。
5. 后端离线时发送按钮禁用；客户端可以浏览和搜索最近 200 条文本缓存，
   重新联网后不会自动发送。
6. `botler-home` 项目可以在应用内容区打开并隐藏注入的网页导航，
   `botler-home` 仓库不需要桌面端专用改动。
7. 编码 Agent 启动器使用当前电脑的 CLI、`DATA_ROOT` 和模型额度，
   不依赖 Botler 后端或 Tailscale；关闭终端会结束其进程。
