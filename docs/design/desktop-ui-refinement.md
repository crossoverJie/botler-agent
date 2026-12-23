# Botler 桌面端 UI 精修方案

状态：P0–P1 已实施；P2 待排期。本文是 [`desktop-ui-implementation.md`](./desktop-ui-implementation.md)
与 [`chat-timeline-visual.md`](./chat-timeline-visual.md) 之后的第三轮视觉打磨，目标是
"让界面显得精致"，不改变产品结构和后端协议。

参考对象：**MyTwig 0.8.2**（`/Applications/MyTwig.app`，本地安装，无源码）。通过其
二进制中的 `MyGoWindowDelegate`、`dev.mygo.file-list`、`mygo: AppKit failed to start drag`
等符号可确认它同样由 mygo 构建，因此其视觉手法都能落在我们现有的 mygo 依赖上
（`ui.Toolbar` / `ui.Tabs` / `ui.Sidebar` / `ui.SearchField` / `ui.Switch` /
`ui.Segmented` / `ui.MenuButton`），不需要新依赖。

## 1. 结论

MyTwig 的精致感来自四件事，而不是私有控件：

1. **稳定的排版与对齐**：三层字号、三层灰、accent 只用于交互和选中、语义色只用于状态；
2. **克制的容器**：分组靠留白、1px hairline 和对齐建立，而不是到处画卡片和阴影；
3. **原生平台范式**：设置页是"分组导航 + 双列表单"，主窗口是"无边框图标工具栏"；
4. **明确的选中态**：accent tint 背景 + accent 图标/文字，而不是 7% 黑的浅灰。

## 2. 现状差距

以当前 `botler-desktop`（`make build-desktop`，1180×780 浅色）与 MyTwig 截图逐项对比：

| 维度 | MyTwig | 当前 Botler |
|---|---|---|
| 侧栏 | 分组标题 + 搜索框 + 蓝色图标 + 选中项 accent 染色 | 单一 `Workspace` 分组；选中态是 7% 黑浅灰，图标全灰；底部状态是两行调试信息，版本号截断为 `v2.0.2-g91f4bee-dirty (9...` |
| 顶栏 | 无边框图标按钮 + 分隔线分组 + 数字 badge，只有主操作突出 | `Refresh` / `Run Agent` / `⌘K` 三个带边框按钮并排；低频的 `Refresh` 占用了文字 |
| 信息层级 | 11 灰 / 13 正文 / 20 标题；accent 只用于交互和选中 | accent 使用分散；卡片普遍 `Border + Shadow` 叠加 |
| 设置/表单 | 左侧分组导航，右侧右对齐 label / 控件列 / 下方说明；Switch、Segmented；无卡片嵌套 | `card` 纵向堆叠，label 在输入框上方，分类挤在一个 `Categories` 分组，Save 在窗口顶栏 |
| 列表与详情 | 分组头带计数（本地 (1) / 远程 (316)）；行 hover/选中 tint；详情头 + 徽标 + 分段视图切换 | Search / Activity / Data 各自为政，分组头、计数、详情结构没有统一模式 |

截图里能直接看到的"不精致"细节：

1. **每条助手消息上方挂着 `success` 小字**：`chat.go:265` 的 `assistantStatus` 只映射了
   `failed` / `cancelled`，其余 result 状态原样输出。
2. **时间线左轨几乎不可见**：`chat_timeline.go` 用 `Palette.Border`（10% 黑）画 1px 脊线，
   节点 8px；时间与轮次头基线不对齐。
3. **用户卡片同时有 border + shadow**；`Jump to latest` 是带阴影的白色胶囊，像网页浮窗；
   日期头 `Today · 14 messages` 孤零零放在左上，缺少分组头的视觉分量。
4. **Composer 噪音**：常驻快捷键提示（`Enter send · Shift+Enter newline · Esc stop`）与
   模型 chip（`ds/ypsx/deepseek-v4-pro`）每轮都在；输入框阴影偏重，disabled 的 Send 是
   半透明蓝。
5. **设置窗口**整体仍偏"表单堆叠"，与 MyTwig 那种安静、对齐、留白充足的设置页差距最大。

## 3. 非目标（不照搬）

- **四栏密集布局与提交图**：Botler 是 chat-first，保持"侧栏 + 单主区"；最多把 Agent
  终端做成 tab。
- **macOS 专属观感**：不照搬毛玻璃、系统蓝 `#007AFF`、SF Symbols 风格。保留暖纸底 +
  `#2568BE` accent + 五色 lane；MyGo 的跨平台一致性优先。
- **为像而加功能**：主侧栏搜索、设置搜索框等可以后置，不为了视觉对齐一上来就加。
- **不改后端协议**：`internal/conversation`、`internal/desktopclient`、`internal/desktopapi`
  不改；所有改动局限在 `cmd/botler-desktop/`（以及必要的测试）。

## 4. 实施计划

### P0：精修一轮（0.5–1 天，不改结构）

目标：前后截图对比，观感明显变干净。

1. **去掉状态噪音**（`chat.go:224` / `265`）：只在失败/取消时渲染状态（红色小圆点 +
   文案）；`success` / `ok` / 空一律不显示。
2. **顶栏改 `ui.Toolbar`**（`view.go:93`）：右上角三个控件全部去掉方框，统一为 MyTwig
   式的无边框工具栏按钮（默认无背景/无边框，hover 出 `SurfaceHover`，按下出
   `SurfacePressed`），用 `ui.Divider` 分组，右侧 padding 与内容列对齐：
   - **Refresh**：只留旋转图标（16px）+ tooltip `Refresh timeline`，保留离线时的
     disabled 态；不再显示 "Refresh" 文字。
   - **Run Agent**：改为图标 + 文字的工具栏按钮（无边框），仍是终端打开时 disabled；
     若终端升级为 tab（P2），则并入 tab 栏，不再占顶栏。
   - **⌘K**：不再做成带边框的胶囊，改为工具栏里的命令入口图标按钮（command 图标）+
     tooltip `Command palette (⌘K)`；或一个极简的搜索样式按钮 `Search… ⌘K`（P2 视
     主顶栏空间决定），不放重边框。
   - 圆角保持 6–8，按钮尺寸 28–30px；图标 15–16px。最终形态：Refresh 仅图标 + tooltip，
     Run Agent 图标 + 文字（唯一带文字的动作），`⌘K` 仅图标 + tooltip。
3. **侧栏选中态染色**（`view.go:52` + `theme.go`）：选中项背景用 accent 10–12% tint，
   图标和文字用 accent；章节标题提高一档字重；底部状态压成一行
   `● Connected · v2.0.2`，完整版本放 tooltip / popover，不在 UI 里截断。
4. **Composer 降噪**（`chat.go:278`）：快捷键提示改为仅在聚焦且为空时显示（或只放在
   placeholder）；模型 chip 移出 composer，改放顶栏/状态 popover/设置；阴影减弱为单层
   轻阴影；disabled 的 Send 用中性灰而非半透明蓝。
5. **时间线收口**（`chat_timeline.go`）：脊线换 `BorderStrong`；时间与轮次头垂直对齐；
   用户卡片 border / shadow 二选一（保留 border，去 shadow）；`Jump to latest` 去阴影，
   与 toolbar 按钮统一；日期头改成左右 hairline + 计数的分组头样式，滚动时吸顶。
6. **测试**：`theme_test.go` 断言新 token，`layout_test.go` 断言顶栏/侧栏关键 rect。

### P1：设计 token + 组件库 + 设置页重做（1–2 天）

"精致"的根本，参考 MyTwig 设置页范式。

1. **`theme.go` 显式 token**：
   - 间距：4 / 8 / 12 / 16 / 24；
   - 圆角：6（控件）/ 10（面板）/ 12（浮层）/ 999（胶囊）；
   - 字号：11 meta / 13 body / 15 section / 20 title；
   - 三级灰：`Text` / `TextMuted` / `TextFaint`；两级边线：`Border` / `BorderStrong`；
   - `accentSoft`（accent 10% tint，选中底）；
   - **阴影只用于浮层**（popover / dialog / lightbox），列表和卡片不再默认带 Shadow。
2. **`components.go` 补齐**：`toolbarButton`（无边框图标 + tooltip）、`sectionLabel`、
   `formRow(label, description, control)` 两列布局、`settingsGroup`、`listRow`、
   `statusDot`、`banner` 三态（info / warn / error）。
3. **设置窗口重做**（`settings.go:80`）：
   - 左侧导航按组拆：`Engine`（Backend / Tailscale / Paths）、`Agent`（Coding Agent）、
     `Advanced`（Backend Config）；选中项 accent tint + 蓝色图标；
   - 右侧页标题 20px Semibold；正文为两列表单：左列 160–180px 右对齐标签，右列控件
     宽度统一（约 320px），控件下方 11px 灰色说明，必要时加 ⓘ tooltip；
   - 布尔项换 `ui.Switch`，2–3 选一换 `ui.Segmented`，选择器用 `ui.Select`；去掉所有
     `card` 嵌套；
   - 保存操作合并进顶栏：主按钮 `Save & reconnect` + 次按钮 `Save`，旁边一个未保存提示；
     状态消息用轻提示，不在侧栏底部常驻一行。
4. **图标统一**：lucide `stroke-width` 2 → 1.75（16px 下更接近 SF Symbols 的纤细感），
   侧栏/工具栏图标尺寸统一 15/16。

### P2：按页面提升信息质感（2–3 天，按收益排序）

1. **Chat**：轮次头重做（渠道图标 + 项目 pill + hover 才出现的复制/操作按钮）；流式
   `Thinking…` 改成更安静的动点；Markdown 代码块/表格/引用统一 token；图片缩略图圆角 +
   hover 遮罩；Lightbox 头部改图标关闭 + 文件名 + ESC 提示；空状态排版向留白感靠拢。
2. **Search**：工具栏统一（SearchField 占主位 + 日期/筛选用 Select/Segmented 一行排开）；
   结果按天分组 + 计数；命中词高亮；空/加载/错误三态一致。
3. **Activity**：顶部四个指标从卡片改成一条 stat strip（label 小灰 / value 大号 /
   hairline 分隔）；列表 + 详情用 1px 分隔线；日志里 hash/path 用等宽字体。
4. **Data**：项目卡片改轻（图标 tile + 标题 + 两行描述 + hover 出箭头/边框加深）；详情页
   头改面包屑式（图标 + 名称 / 路径小灰 + 右侧 "Open in browser" 图标按钮）。
5. **Agent 终端**：从"替换整个页面"改为 tab（或至少使用统一顶栏/tab 样式），与 MyTwig
   的 tab 顶栏语言一致。

## 5. 验收

- 固定两个窗口尺寸（1180×780、1440×900）与浅/深色，各截 before/after 一组图放进 PR；
- 颜色对比度 ≥ AA（尤其 11px 灰字与 disabled 按钮）；
- `go test ./...`、`go vet ./...`、`gofmt -l .` 全绿，新增 token / layout 断言；
- 键盘焦点环与焦点顺序不得退化；
- 不引入新的第三方依赖（只用现有 mygo 控件）。

## 6. 建议顺序

先只做 **P0**：改动集中在 `view.go` / `chat.go` / `chat_timeline.go` / `theme.go`，
一两天内即可让截图观感上一档；验收后再决定 P1 的 token 重构与设置页重做是否一次性
做完，P2 按页面收益逐个进行。
