# Botler 桌面端 UI 实现方案

状态：已实施（M0–M5）。本文是 [`desktop-app.md`](./desktop-app.md) 在"原生桌面界面"
部分的实现级方案，覆盖视觉规范、布局修复、组件结构和实施顺序。

## 已确认的决策

1. 侧栏使用 MyGo 原生 `ui.Sidebar`，v1 只做展开态（折叠窄图标轨道与
   `ui.Sidebar` 的必填 label 不兼容，延后；若以后需要折叠，整体换成
   自绘侧栏）。
2. 窗口背景先做渐变背景，不做 macOS Vibrancy / 毛玻璃。
3. 升级 `github.com/egoist/mygo` 依赖，目标为当前 `main` 的最新提交
   （本地 `../mygo` 为 `26888ed3a`，`origin/main` 已到 `e4ecdefa0e78`，
   均包含 `v1.0.0-beta.14` 之后的滚动、Markdown 和 Tester 修复）。
4. 主题采用暖纸底 + 单一 sky 蓝 accent + 五色语义 lane（用户/Agent 节点、
   项目 chip），参考 MyTwig 的配色；浅色 / 深色各一套，见"主题与视觉
   token"。

参考来源：

- MyGo 当前源码与文档：`../mygo`、`../mygo/docs/ui/*`
- MyGo 官方原生 UI 示例：`examples/markdown-chat`、`examples/launcher`、
  `examples/gallery`
- Kero：`/Users/chenjie/Downloads/tmp/kero`（设计手法参考：light/dark
  调色板、隐藏标题栏与拖拽区、渐变背景、细边框层级、`ui.Tester` 视图测试）
- 注意：Kero 钉的是 MyGo 0.9.x 的 `ui.Row(c)` 旧 Context API，**不能照抄
  调用写法**；本文所有示例都按 MyGo 1.0 的函数式 API（`ui.Column()` 读隐式
  `ui.Current()`）编写。

## 1. 现状问题与根因

### 1.1 布局溢出（输入框被裁、时间轴无法滚动）

已在 1180×780 窗口中用 40 条消息复现：输入框 `Message Botler` 的
rect 为 `Y=768 H=29`，窗口高度 780，输入框被裁掉一半。

根因链：

1. `view.go` 的 `mainColumn` 为 `Grow(1), Height(Fill), MinWidth(0)`，
   缺 `MinHeight(0)`。
2. 页面根样式 `app.go:489` 的 `pageStyle` 为 `Width(Fill), Height(Fill)`。
   `chatView` 是 `mainColumn`（Column，且内部已有 topBar）的子节点，
   `Height(Fill)` 解析成父容器完整高度的 100%，而不是 topBar 之后剩余
   的高度。页面从 y≈50 开始又占 780，整体底部溢出窗口。
3. 溢出后 composer 被推到窗口外并被压缩，`ui.List` 的视口也超出了窗口
   可视区域，所以表现为"不能滚动"。
4. `chat.go` 里 List 外面多包了一层 `ui.Box`；composer 根列没有
   `NoShrink`；`chatMarkdownOptions`（`chat.go:18`）是零值，未开启
   `PreserveLineBreaks` 和流式 reveal 节奏。

### 1.2 视觉与交互未实现

- 只有 `s.Palette` 默认色和零散样式 bundle，无设计 token、无浅/深色
  适配、无渐变背景。
- 侧栏是纯文字按钮（折叠后显示 `C/S/F/D/A`），无图标、无选中/悬停态、
  无键盘导航。
- 命令面板是手写 `ui.Dialog` 列表，不支持模糊搜索和键盘选择。
- 各页面为裸 `Button`/`Text` 堆叠，缺少统一的页头、卡片、列表行、表单
  字段、空状态和错误条组件。

## 2. 主题与视觉 token

方向参考 Raycast Agents：紧凑、低对比层级、圆角面板、少量高亮；暗色以
近黑/炭灰分层加细白边，亮色以暖白分层加细黑边；正文不使用聊天气泡式的
重背景。

### 2.1 颜色

在 `cmd/botler-desktop/theme.go` 中基于 `ui.LightTheme()` /
`ui.DarkTheme()` 覆盖 `ui.Theme` 的调色板字段，并声明两套额外 token。

| 语义 | 浅色 | 深色 | 用途 |
|---|---|---|---|
| Background | `#F6F7F4` | `#0F1112` | 窗口底色（暖纸白） |
| 渐变起点 / 终点 | `#FAFBF8` → `#ECEEE8` | `#171A1B` → `#0B0D0E` | 根背景线性渐变 |
| 顶部光晕 | `#FFFFFF` 55% | accent `#6AAAF5` 8% | 右上角径向/线性淡光 |
| Sidebar | `#ECEEE8` | `#141718` | 侧栏面板 |
| Surface | `#FFFFFF` | `#171A1B` | 卡片、输入框、控件 |
| SurfaceHover | `rgba(17,20,23,0.04)` | `rgba(255,255,255,0.06)` | 悬停 |
| SurfacePressed | `rgba(17,20,23,0.07)` | `rgba(255,255,255,0.10)` | 按下、选中底色 |
| Border | `rgba(17,20,23,0.10)` | `rgba(255,255,255,0.08)` | 卡片/控件描边 |
| BorderStrong | `rgba(17,20,23,0.16)` | `rgba(255,255,255,0.14)` | 强调描边、复选/单选 |
| Text | `#111417` | `#E6E9E6` | 正文 |
| TextMuted | `#5D646C` | `#949B98` | 辅助说明、meta |
| TextFaint | `#7A827E` | `#7C8480` | 时间戳、提示 |
| Accent | `#2568BE` | `#6AAAF5` | 主操作、焦点环、选中 |
| AccentHover | `#1E59A6` | `#85BCF8` | 主操作悬停 |
| AccentPressed | `#184A8A` | `#5A9AE8` | 主操作按下 |
| AccentText | `#FFFFFF` | `#0B1520` | accent 上的文字 |
| Danger | `#D04545` | `#F06A6A` | 错误、失败状态 |
| Warning | `#C08A14` | `#E7B445` | 告警、连接中 |
| Success | `#1F9D73` | `#3FCF98` | 已连接、完成 |
| Selection | `rgba(46,120,210,0.16)` | `rgba(106,170,245,0.22)` | 文本选区 |
| Focus | 同 Accent | 同 Accent | 焦点环 |
| 阴影 | `rgba(0,0,0,0.08)` | `rgba(0,0,0,0.35)` | 卡片/浮层轻阴影 |

`Accent` 取 sky 蓝的深一档（`#2568BE`），白字对比度约 5.5；参考站的
`#2E78D2` 作主按钮底时白字只有 4.44，低于正文 AA，因此只在 lane 色和
描边/选中态里出现。

**五色 lane**（`laneSky` / `laneJade` / `laneRose` / `laneOchre` /
`laneViolet`，同样用 `s.LightDark` 定义，供语义着色使用，不做装饰）：

| Lane | 浅色 | 深色 | 当前用途 |
|---|---|---|---|
| Sky | `#2E78D2` | `#6AAAF5` | 用户消息节点；cron 触发点；`read`/`history` 工具 chip；项目 chip |
| Jade | `#1F9D73` | `#3FCF98` | Agent 消息节点（描边）、Success；interval 触发点；`run` 工具 chip；项目 chip |
| Rose | `#D94A72` | `#F2769A` | `memory` 工具 chip；项目 chip（哈希落到该 lane 时） |
| Ochre | `#C08A14` | `#E7B445` | Warning；at 触发点；`write`/`edit` 工具 chip；项目 chip |
| Violet | `#7C5CD0` | `#A891F0` | once 触发点；`schedule` 工具 chip；项目 chip |

每个 lane 另有一组配色（`lanePalettes`：实心圆点 `dot`、chip 文字、浅底、
细边）。浅色文字比 lane 本色深一档、深色文字浅一档，保证 11px 文字在浅底
上的对比度（最低约 4.5）。项目 chip 的颜色由项目名 FNV-1a 哈希对 5 取模
决定（`projectLane`），同名项目跨会话稳定、不随排序变化。

lane 色按以下语义落到各处，不做纯装饰：

- Chat 时间线：用户/Agent 节点（sky/jade），轮次头项目 chip（哈希 lane）。
- Search：结果里的项目 chip 使用同一哈希 lane。
- Data：项目卡片的图标底与图标色使用项目的哈希 lane（`face`/`text`）。
- Schedules：列表行按触发方式显示 lane 圆点（cron=sky、interval=jade、
  at=ochre、once=violet）；运行历史状态文字按 `statusColor` 着色
  （success/auto-fixed=Success，error/validation-failed=Danger，
  unknown-project/duplicate=Warning，其余 TextMuted）。
- Activity：任务状态文字同上；项目名以哈希 lane chip 显示；日志详情里的
  工具调用以 chip 列出（`toolLane`：read/history=sky、write/edit=ochre、
  run=jade、schedule=violet、memory=rose，出错时文字用 Danger，未知工具
  保持中性 chip）。

额外 token（`ui.Theme` 未覆盖的侧栏底色、TextFaint 等）使用
`style.LightDark(light, dark)`。注意它的签名是
`LightDark(light, dark Color) Color`，只能作为颜色值传给具体样式属性
（如 `s.Background(s.LightDark(...))`、`s.TextColor(s.LightDark(...))`），
不是独立的 style attr；同样随外观切换，不写 `s.Dynamic`。

`Sidebar` 不在 `ui.Theme` 中，且 `ui.Sidebar` 的默认 base style 使用
`Palette.Surface`，需要在 `theme.go` 定义包级颜色
`var sidebarBG = s.LightDark(s.Hex("#ECEEE8"), s.Hex("#141718"))`，并在
侧栏容器上显式覆盖 `s.Background(sidebarBG)`（见 §3.2）。

### 2.2 形状、字体、间距

- `Theme.Radius = 6`（保持 MyGo 默认值；内置控件圆角按 6 设计，菜单 8、
  segmented 4 会随之浮动，不额外改为 7）；卡片圆角 12，
  输入框/Composer 外框圆角 12，胶囊/标签 999。
- `Theme.FontSize = 13`；页面标题 15–16 Semibold；分区标题 12–13
  Medium；meta/时间 11–12 TextMuted；路径、代码用等宽字体（Markdown
  内置代码块样式跟随主题）。
- `Theme.Spacing = 4`；常用间距 4 / 8 / 12 / 16 / 24。
- 卡片结构：`Surface` 背景 + 1px `Border` + 轻阴影；需要层级时只用边框
  和底色区分，不堆叠重阴影。

### 2.3 主题注入

在 `view()` 和 `settingsView()` 开头统一注入：

```go
c := ui.Current()
ui.Effect(func() {
	prefs := c.Preferences()
	c.SetThemes(
		botlerLight.WithPreferences(prefs).WithAccent(botlerAccentLight),
		botlerDark.WithPreferences(prefs).WithAccent(botlerAccentDark),
	)
})
```

- 跟随系统浅/深色外观。
- `WithPreferences` 让高对比度、文本缩放生效；`WithAccent` 在最后调用，
  固定 Botler 的 accent，不被系统 accent 覆盖。
- 流式 Markdown 的淡入由 MyGo 按 Reduce Motion 自动关闭，无需额外判断。

### 2.4 渐变背景

参考 Kero 的 `backdrop` 思路，但保持简单：

- 主窗口根容器使用 `ui.GradientFill` 绘制 135° 线性渐变；
- 内容区最底层放一个绝对定位（`s.Position(s.Absolute)`）的装饰层，叠加
  右上角的淡光（浅色为白色柔光，深色为 accent 低透明度），并调用
  `Element.PassThrough(true)`（`ui/inputmore.go`）让指针事件穿透到下层，
  style 里没有 pointer-events 之类的属性；
- 外观切换通过读取 `c.Theme().Dark` 的动态 style 返回预先定义的包级
  渐变指针（`&gradLight` / `&gradDark`）。渐变必须在包里只创建一次并
  复用同一实例：MyGo 按实例地址比较渐变（`sameValue`），每次渲染新建
  会导致样式比较不稳定、反复失效；
- 页面根节点不再绘制不透明背景（当前 `pageStyle` 的
  `s.Background(s.Palette.Background)` 要去掉），让渐变透出；侧栏仍使用
  独立底色（`Sidebar` token）。

## 3. 窗口外壳与导航

### 3.1 窗口

`cmd/botler-desktop/main.go`：

- 主窗口增加 `TitleBarStyle: mygo.TitleBarHiddenInset`（macOS 红绿灯内嵌，
  其它平台等价于隐藏标题栏），保留现有 `Width/Height/MinWidth/MinHeight`
  与 `desktopclient.Profile.WindowWidth/WindowHeight` 的尺寸持久化。
  **不使用 `StateKey`**：`WindowOptions.StateKey` 会覆盖 `X/Y/Width/Height/
  Maximized/FullScreen` 并存入 `window-state.json`，与现有 profile 持久化
  互相覆盖；v1 二选一，保留现有 profile 方案，窗口位置/最大化的恢复不在
  本次范围。
- 设置窗口同样使用隐藏标题栏内嵌样式，不添加 `StateKey`。
- 窗口内容顶部为一体化工具栏（约 52 DIP 高）：
  - 用 `Element.DragWindow()` 作为拖拽区，双击缩放由 MyGo 处理；
  - 安全区从 `c.TitleBar()` 读取：`Height`、`Left`、`Right`、`Bottom`、
    `ControlsLeft`、`ControlsRight`。工具栏左右内边距用
    `b.Left` / `b.Right`，高用 `max(b.Height, 32)`；macOS 上 `b.Bottom`
    是红绿灯下沿，侧栏顶部内容从 `b.Bottom` 开始；位于红绿灯下方的侧栏
    建议宽度取 `b.Left + b.ControlsLeft`（`b.Left` 只是到 zoom 按钮为止，
    这是让红绿灯前后留白对称的建议值，不是安全下限）；全屏时这些值归零，
    样式需动态跟随；
  - 左侧显示页面标题（终端打开时显示 `Local Agent` + agent 名称/目录）；
    删除 `navItems` 后，标题改由独立的 `pageTitles` 表按 `a.nav` 查找
    （`chat→Chat`、`schedules→Schedules`、`search→Search`、`data→Data`、
    `activity→Activity`，找不到时回退 `"Botler"`），侧栏项标签复用同一份
    标题表；
  - 右侧为页面级主要操作（Chat 的 Refresh）、`Run Agent`、`⌘K` 按钮；
    后端状态移入侧栏底部（符合 `desktop-app.md` 的导航布局）；
  - 不使用系统默认标题文字。

### 3.2 侧栏

v1 **只实现展开态**，使用 `ui.Sidebar`（`github.com/egoist/mygo/ui`）：

```go
ui.Sidebar(a.nav, func() {
	ui.SidebarSection("Workspace", nil, func() {
		ui.SidebarItem("chat", icons.chat, "Chat")
		ui.SidebarItem("schedules", icons.calendar, "Schedules")
		ui.SidebarItem("search", icons.search, "Search")
		ui.SidebarItem("data", icons.grid, "Data")
		ui.SidebarItem("activity", icons.activity, "Activity")
	})
}).Style(s.Width(200), s.Background(sidebarBG))
```

- `ui.Sidebar` 的 base style 固定为 `Overflow(Scroll)` + `NoShrink` +
  `Background(Palette.Surface)`，所以宽度和底色都要像上面这样显式
  `.Style(...)` 覆盖。
- `ui.Sidebar` 自带键盘上下选择、字母跳转、选中态和无障碍树；宽度 200
  DIP。MyGo 文档建议红绿灯下方的侧栏宽度取 `b.Left + b.ControlsLeft`，
  让红绿灯前后留白对称（这是建议值，不是安全下限），实现时可按
  `c.TitleBar()` 微调。
- **不做折叠窄图标轨道**：`ui.Sidebar` 的 `SidebarItem(id, icon, label)`
  要求 label 必填，没有仅图标模式，无法在 `ui.Sidebar` 内实现“折叠成
  60 DIP 图标栏”。如果要做折叠，必须整体换成自绘行组件并同时重做键盘
  导航与无障碍，不能与 `ui.Sidebar` 混用两套实现。因此 v1 去掉折叠按钮，
  删除 `sidebarClosed` 信号、`app.go:190` 的初始化、`app.go:368` 与
  `view.go:66` 的 profile 写入点；`Profile.SidebarCollapsed` 字段本身
  保留不改（向后兼容，v1 不读取也不写入）。若后续确需折叠，作为独立任务
  整体迁移为自绘侧栏（参考 Kero `side.go` 的 `s.Hover` / `s.When` +
  细边框选中态）。
- 侧栏顶部通过外层容器 `s.Padding(top, ...)` 留出 `TitleBar.Bottom` 的
  红绿灯空间（顶部空白区域可 `DragWindow`），侧栏容器本身与
  `ui.Sidebar` 都使用 `Sidebar` 底色 token。
- 侧栏底部固定区域（`ui.Sidebar` 之外）：`Settings` 入口（图标 + 文字，
  点击打开设置窗口，不写入 `a.nav`）、分隔线、后端状态行（`App backend` /
  `External backend` / `Offline` + 状态色圆点）。

### 3.3 图标

新增 `cmd/botler-desktop/icons.go`：

- 使用 Lucide 风格 SVG path，通过 `ui.MustParseSVG` 解析为包级
  `*ui.SVG`（启动时一次）。
- 图标集合：chat、calendar、search、grid(more like layout-grid)、
  activity、settings、chevron-left/right/down、refresh、plus、send(stop)、
  paperclip、command、external-link、trash、check、alert。
- 在 `THIRD-PARTY-LICENSES` 中登记 Lucide（ISC）。
- 所有 `‹ › ⚙ × ⌘K ▦` 等字符图标全部替换为 SVG；只有「Attach」等文字
  按钮按需保留文字 + 图标。

### 3.4 命令面板

用 `github.com/egoist/mygo/ui/command` 替换 `view.go` 的 `paletteView`：

- `pal := command.NewState()` 存在 `desktopApp`，`pal.Label = "Commands"`。
- `ui.Shortcut(ui.Cmd, ui.KeyK, func() { pal.Open.Set(true) })` 保留。
- 命令项**首选直接向 `command.Palette` 传 `func() []command.Item { ... }`**
  （`command.Palette` 的 reader 接受 `func() []T`，会按需重算）。若改用
  `ui.NewMemoFunc`，必须满足两点：equal 传 `slices.Equal` 而不是 `nil`
  （`nil` 每次计算都算变化，会导致 palette 反复重建）；memo 必须在
  view/有 owner 的组件内创建，不能在 `newDesktopApp` 里创建（无 owner
  不会释放）。`[]command.Item` 不可比较，不能用 `ui.NewMemo`。命令内容：
  Chat / Schedules / Search / Data / Activity / Settings，以及
  `botler-home` 最近项目（`a.projects` 中非 URL 项）和 "Back to Chat"；
  `Shortcut` 字段只做展示，按键行为由 app 自身绑定。
- **必须在视图里调用渲染函数**，不能只建 State 和快捷键：
  `command.Palette(pal, items, func(id string) { ... })`（在 `view()` 末尾
  调用一次，类似当前 `paletteView()` 的位置）。
- 命令 ID 必须**非空且唯一**，否则 items 变化时 `ui/command` 会直接
  **panic**（不是返回错误）。采用固定前缀方案：`nav:<id>`（chat、
  schedules、search、data、activity）、`settings`、`project:<projectID>`、
  `back-chat`。`project:<projectID>` 来自外部 `botler-home/projects.json`，
  构建 items 时需跳过 `ID == ""` 的项目并用 `seen` 集合去重（重复项跳过），
  保证任何时候都不产生空或重复 ID。
- 选择后切换 `a.nav`（终端打开时先关闭终端标签），Settings 项打开设置
  窗口；符合 `desktop-app.md` 中"v1 只做导航"的约定。
- 删除自绘的 `paletteView` 和 `paletteOpen` 信号（由 `command.State` 接管）。

## 4. 页面布局契约与滚动修复

### 4.1 统一页面容器

新增共享样式与辅助函数（`components.go`）：

```go
var (
	pageColumn = s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
	pageBody   = s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
	bannerRow  = s.Of(..., s.NoShrink(true))
)
```

布局契约（所有主内容页必须满足）：

```text
mainColumn (Grow(1), Height(Fill), MinWidth(0), MinHeight(0))
├─ topBar (NoShrink)
├─ connectionBanner (NoShrink)
└─ pageColumn (Grow(1), MinHeight(0))     ← 终端或 nav 页面
   ├─ toolbar / pageHeader (NoShrink)
   ├─ banners (NoShrink)
   └─ pageBody (Grow(1), MinHeight(0))    ← 滚动区或双栏区
      └─ List / ScrollView / 内容列 (Grow(1), MinHeight(0))
```

改动点：

- `view.go`：`mainColumn` 增加 `MinHeight(0)`。
- `app.go`：`pageStyle` 改为 `Width(Fill), Grow(1), MinHeight(0)`，去掉
  `Height(Fill)` 与不透明背景；新增 `pageBody`。
- 所有页面根节点（`chat.go`、`schedules.go`、`search.go`、`data.go`
  （3 处）、`activity.go`、`terminal.go`）从 `pageStyle` 迁移到
  `pageColumn`；需要固定页头和大内容区的页面使用
  `pageColumn` → `pageHeader` → `pageBody`。
- 所有 banner、页头工具栏、composer 加 `NoShrink(true)`。
- `data.go` 的网格、Schedules 列表+详情、Settings 滚动区内部都使用
  `Grow(1), MinHeight(0)` 约束。

### 4.2 Chat 时间轴

`chat.go`：

- 删除外层 `ui.Box().Style(chatMessagesStyle)`，List 直接作为 `pageBody`
  的 `Grow(1), MinHeight(0)` 子节点：
  ```go
  ui.Show(func() bool { return len(a.messages.Get()) == 0 }, emptyStateView, func() {
      ui.Show(a.timelineHasMore, func() {
          ui.Row().Style(loadOlderBar, s.NoShrink(true)).Children(func() {
              ui.Button("Load older messages").OnClick(a.loadOlderTimeline)
          })
      })
      a.chatList = ui.List(a.messages, key, a.messageRow).
          RowStyle(s.Padding(0)).Style(s.Grow(1), s.MinHeight(0))
      if a.scrollLatestOnce { ... }
  })
  ```
- 保留 `ui.List` 虚拟化；不要改用 `ScrollView`。
- 示例里的 `loadOlderBar` 定义在 `components.go`：
  `loadOlderBar = s.Of(s.Width(s.Fill), s.Justify(s.Center), s.Padding(8))`，
  与 `s.NoShrink(true)` 一起使用。
- 滚动跟随沿用现有 `followStream`：仅当 `chatList.Visible()` 的最后一行
  就是当前末尾时跟随。
- 加载更早消息时保持滚动锚点：在 `loadOlderTimeline` 更新前记录首行可见
  索引，更新后把原首行滚回原位（通过 `List.ScrollTo(原索引+新增数, s.Start)`
  或在更新后一次 `ui.AfterFrame` 完成），并用 Tester 验证不跳动。
- 键盘滚动（滚轮、PageUp/PageDown、Home/End）由 `ui.List` 自带；确认
  页面内没有外层滚动容器截获滚轮事件。

### 4.3 Composer

`chat.go` 的 `composerView` 重写为固定高度自适应的卡片：

- 根列：`Width(Fill), Align(Center), Padding(12, 18), NoShrink(true)`，
  不加 `BorderWidth` 分隔线（靠留白和卡片描边）。
- 卡片：`Width(Fill), MaxWidth(840), Surface 背景, 1px Border, Radius 12,
  轻阴影, Padding(10, 12), Gap(8)`。
- 第一行：`TextArea`（无边框、透明底，`Lines(1, 6)`，`MinHeight(0)`，
  `s.MaxHeight(160)`，聚焦环由外层卡片通过 `FocusWithin` 呈现）；
  `Placeholder("Message Botler")`；保留 Enter 发送 / Shift+Enter 换行 /
  Esc 停止。
- 第二行（工具栏，`NoShrink`）：左侧 Attach 图标按钮 + 上下文 chip
  （`provider/model`，来自 `health`）；右侧 Send（主按钮，
  带图标；流式时换成 Stop / Cancelling…）。
- 附件预览在 TextArea 上方换行排列（缩略图 + 文件名 + 移除），保留现有
  8MB 与 MIME 校验逻辑。
- 离线提示：卡片内一行 muted 文案 + Retry 按钮，不弹窗。
- Composer 任何一行都不能被压缩：卡片内各行和卡片本身都 `NoShrink`，
  `TextArea` 仅自身内部滚动。

### 4.4 流式 Markdown

`chat.go`（`chatMarkdownOptions` 定义在 `chat.go:18`）：

```go
var chatMarkdownOptions = markdown.Options{
	PreserveLineBreaks: true,
	Reveal: &markdown.Reveal{
		Unit:    markdown.ByWord,
		CatchUp: 400 * time.Millisecond,
		Fade:    300 * time.Millisecond,
	},
}
```

- `messageRow` 保持 `markdown.Stream(message.text, message.done, &chatMarkdownOptions)`。
- 回复消息完成且 `md.Revealed()` 为 true 后才显示复制按钮（通过
  `ui.Watch` 把 `md.Revealed()` 同步到 `chatMessage.revealed`），避免文字
  还在淡入时布局跳动。

## 5. Chat 视觉细节

时间线方案（左轨时间刻度、轮次分组、日期轨等）详见
[`chat-timeline-visual.md`](./chat-timeline-visual.md)。要点：

- 正文列：`MaxWidth(840)` 居中，左右安全边距 18；左侧 56 DIP 时间轨：时间
  用 11px `TextFaint` 等宽数字，只在轮次首条显示；节点用户为实心 sky
  圆点、Assistant 为空心 jade 圆点；同一轮次内 1px `Border` 脊线连续，
  跨轮次/跨天断开。
- 日期分隔：`Today` / `Yesterday` / `Monday, Jan 2`，`TextFaint` 小字居中，
  两侧 1px `Border` 短横线，后跟当日计数 `· N messages`；列表上方固定
  26 DIP 日期轨，视口顶部看不到当日分隔时补显当天。
- 轮次头：每轮只在首条消息上方出现一次，渠道图标 + 名称（Telegram /
  WeChat / Desktop / CLI / Scheduler，未知渠道只显示名称）+ 项目 chip
  （底色/描边/文字随项目名的 lane 色）；
  时间只在左轨刻度出现，避免重复。
- 用户消息：transcript 左对齐（与左轨对齐），`Surface` 卡片 + 1px `Border`
  + Radius 12，MaxWidth 680，`Selectable`；不显示头像。
- Assistant 回复：左对齐文档流，无气泡背景；失败和取消使用 `Danger` 色状态
  标识，不把状态文字混进 Markdown 正文（取消时保留 partial 文本 + 独立状态行）。
- 流式中：`Thinking…` 为带小圆点/轻微脉冲的状态行（中性色），完成后消失。
- 消息操作：每条消息提供复制按钮（轮次首条在轮次头右侧，其余消息在正文
  下方右侧；悬停或聚焦时显示，回复需完成且 Markdown 完全淡入后才显示，
  复制成功显示 1.5s 对勾），可访问名称
  `Copy message: <正文前 40 字>`。
- 滚动：向上滚到顶自动加载更早一页（in-flight 去重、保持锚点），顶部
  "Load older messages" 保留为兜底并显示加载中；离开底部后右下角出现
  `↓ Jump to latest` 药丸，点击回到末尾并继续跟随流式回复。
- 空状态：图标 + 标题 + 说明（区分归档未开启与暂无消息），居中于内容区。
- 页面内不再重复放置标题栏（标题由全局工具栏显示）；每行提供可访问名称
  （`09:24 Telegram, You: …`）。

## 6. 其余页面与 Settings

统一使用 `components.go` 的 `pageHeader(title, subtitle, actions)`、`card`、
`listRow`、`field`、`banner`、`emptyStateView`、`chip`，去掉页面内零散样式。
组件 `emptyState` 定名为 `emptyStateView`，避免与 `app.go:496` 现有样式
bundle `emptyState` 重名（旧 bundle 在本次改造中删除，见 §7）。

- **Schedules**（`schedules.go`）：左列表 300 宽（卡片行，选中态用 accent
  细边/浅底），右详情为可滚动表单卡片；页头放 `New schedule`、`Refresh`，
  删除等低频操作进 `…` 按钮（PopoverMenu）；下次执行预览和运行历史沿用。
- **Search**（`search.go`）：页头 + 搜索框/日期行 + 结果卡片列表；保留
  离线本地搜索提示。
- **Data**（`data.go`）：首页卡片网格（图标、名称、描述，hover 抬升底色）；
  项目页顶部原生工具栏（返回、项目名、刷新、`…` 中"在系统浏览器打开"），
  其余区域全留给 WebView。
- **Activity**（`activity.go`）：概览指标卡（token 用量、摘要）+ 日志列表
  + 详情，窄宽度下先列表后详情。
- **Terminal**（`terminal.go`）：沿用页容器修复；顶部显示返回 Chat、
  Agent 名称、工作目录和停止按钮。
- **Settings**（`settings.go`）：左侧分类改用 `ui.Sidebar`
  （`a.settingsCategory` 已有 `backend/tailscale/paths/agent/backend-config`
  五个 ID，可直接作为选项 ID），右侧内容区按分区卡片组织，表单使用统一
  `field` 组件；窗口使用同一套主题和渐变背景。

## 7. 代码结构

新增：

| 文件 | 内容 |
|---|---|
| `cmd/botler-desktop/theme.go` | `botlerLight` / `botlerDark` 主题（`Theme.Radius = 6`）、额外 token（`s.LightDark` 作为颜色值，含 `sidebarBG`）、包级复用渐变实例、`applyTheme(c)` |
| `cmd/botler-desktop/components.go` | 共享样式与组件：`pageColumn`/`pageBody`/`pageHeader`/`card`/`listRow`/`field`/`banner`/`emptyStateView`/`chip`/`iconButton`/`loadOlderBar`、`pageTitles` |
| `cmd/botler-desktop/icons.go` | Lucide SVG 集合与 `*ui.SVG` 变量 |

修改：

| 文件 | 改动 |
|---|---|
| `go.mod` / `go.sum` | 升级 `github.com/egoist/mygo` |
| `cmd/botler-desktop/main.go` | 隐藏标题栏内嵌（不加 `StateKey`）、`TitleBarHiddenInset`、窗口选项 |
| `cmd/botler-desktop/view.go` | 根渐变背景、标题栏拖拽区、`ui.Sidebar`、`ui/command` 命令面板、布局链修复；**删除**现有 `sidebarFull`/`sidebarCompact`/`navItemStyle`/`navActiveStyle`/`navItems`/`navItem` 类型、`paletteView`，以及 `paletteOpen`/`sidebarClosed` 信号及 `view.go:66` 的 profile 写入点；`⌘K` 按钮（`view.go:144`）改为 `pal.Open.Set(true)`；`topBarView`（`view.go:126-133`）的标题改为查 `pageTitles` |
| `cmd/botler-desktop/app.go` | `pageStyle` 改造、命令面板状态字段（`*command.State`）；移除 `paletteOpen`/`sidebarClosed` 字段，以及 `app.go:190` 的 `sidebarClosed` 初始化和 `app.go:368` 的 `profile.SidebarCollapsed` 写入点；删除旧样式 bundle `app.go:490-496`（`toolbarStyle`/`mutedStyle`/`smallMuted`/`cardStyle`/`backendPill`/`sectionTitle`/`emptyState`），同步替换 `view.go`/`chat.go`/`data.go`/`activity.go` 等调用点到 `components.go` 的新样式或组件 |
| `cmd/botler-desktop/chat.go` | 布局契约、Composer 卡片、消息/meta/日期/空状态样式、`chatMarkdownOptions`（原文件已有） |
| `cmd/botler-desktop/schedules.go` / `search.go` / `data.go` / `activity.go` / `terminal.go` | 迁到统一页容器与组件，样式统一 |
| `cmd/botler-desktop/settings.go` | `ui.Sidebar` 分类、分区卡片、表单组件 |
| `cmd/botler-desktop/app_test.go` + 新增 `layout_test.go` | 布局边界、滚动、导航、命令面板回归测试 |

`helper_mode.go` 与 `connection.go` 不涉及布局/样式，无 UI 改动；仅随
依赖升级与构建/测试一起验证，不需要迁移页容器契约。

## 8. MyGo 依赖升级

- 当前：`go.mod` 钉 `github.com/egoist/mygo v1.0.0-beta.14`。
- 目标：最新 `main`（至少包含 `26888ed3a`；`origin/main` 为
  `e4ecdefa0e78`）。执行 `go get github.com/egoist/mygo@main`（或钉到具体
  pseudo-version），`go mod tidy`。
- 升级后必须验证：
  1. `go build ./...`、`go vet ./...`、`go test ./...` 全绿；
  2. `go test -race ./...`（CI 变体）通过；
  3. 现有 `cmd/botler-desktop` 的 `ui.Tester` 测试全部通过；
  4. 手动启动桌面端，确认无运行期 panic。
- 重点参考的修复（beta.14 之后）：scrollport 百分比最小尺寸、列表滚动与
  key 保留、Markdown 流式/表格性能与正确性、`Tester.AccessInfo.UnclippedBounds`。
- 检查变更：`git -C ../mygo log --oneline v1.0.0-beta.14..HEAD -- ui style`，
  并对照 `../mygo/docs/ui/migration.md`。
- 风险控制：升级作为独立 PR 先行，避免把 API 变动和 UI 重构混在一起。
  M1 不依赖 M0：布局修复用到的 `s.MinHeight`/`s.NoShrink`/`List.ScrollTo`/
  `List.Visible()`/`Tester.Scroll` 以及 `AccessInfo.Bounds`/`Offscreen`
  在 beta.14 已具备（实施时确认），所以 M0 若因 API 变更卡住，不会阻塞
  M1 先行；`Tester.AccessInfo.UnclippedBounds` 是 beta.14 之后新增的，
  M1 测试不得依赖它。若升级引入阻塞性变更，退回 beta.14 单独排查即可。

## 9. 实施顺序

按 PR 拆分，每个 PR 都包含对应单测与手动验证项：

- **M0（独立 PR）**：升级 mygo 依赖并修复编译/测试。
- **M1（独立 PR，可与 M0 并行）**：布局与滚动修复。
  - `mainColumn`/`pageStyle`/页面容器契约；移除 List 外层 Box；Composer
    `NoShrink` 与最大高度；`chatMarkdownOptions`。
  - 新增 `layout_test.go`：40 条消息下 composer 完整可见（1180×780 与
    920×600）、列表高度受限于视口、滚轮/`tester.Scroll` 后可见行变化、
    composer 多行增长不超上限。
- **M2**：主题、渐变背景、窗口外壳、`ui.Sidebar`（仅展开态）、命令面板、
  共享组件、图标集合。完成后截图确认 `ui.Sidebar` 视觉效果与侧栏底色
  覆盖是否正确；折叠功能不在 v1 范围。
- **M3**：Chat 页视觉打磨（消息、日期、meta、状态、空状态、Composer
  工具栏与附件）。
- **M4**：Schedules / Search / Data / Activity / Terminal / Settings 统一
  改版。
- **M5**：收尾测试与无障碍检查（按钮 `Label`、焦点顺序、键盘导航、
  浅/深色对比度）。

## 10. 测试与验收

自动化（`ui.Tester`）：

1. 40 条消息 + 1180×780 / 920×600：`Send`、输入框 rect 完整位于窗口内，
   composer 高度稳定。M1 阶段只使用 beta.14 已有的
   `AccessInfo.Bounds` / `Offscreen`（或 `Tester.Find`）做边界断言，不依赖
   需等 M0 的 `AccessInfo.UnclippedBounds`。
2. 列表滚动：在消息区 `tester.Scroll` 后，首尾可见行发生变化。
3. 加载更早消息：插入旧消息后原首行仍在相近位置（滚动锚点）。
4. Composer 多行输入：高度增长到上限后停止增长，窗口不溢出。
5. 侧栏：点击/方向键切换页面，`a.nav` 与页面内容同步；`ui.Sidebar` 宽度
   与底色样式生效（展开态，无折叠）。
6. 命令面板：`Cmd+K` 打开，输入关键字过滤，Enter 导航到目标页面/Esc 关闭。
7. 各页面在最小窗口尺寸下无底部溢出（页面根高度 ≤ 可视区）。
8. 现有测试保持通过（不改变测试依赖的用户可见文案，除非同步更新断言）。

手动验证（在 PR 的 Manual Verification Required 中列出）：

- 浅色/深色系统外观切换下主题与渐变背景正常，文字对比度可读。
- 真实流式回复：Markdown 表格/代码/公式渲染，只有位于底部时自动跟随。
- 连续对话 20+ 轮后输入框可见、可输入、可滚动。
- Schedules 编辑、Search、Data WebView、Activity 日志、Settings 各分类交互
  正常。
- 命令面板与侧栏键盘操作；窗口拖拽、红绿灯间距、全屏切换。

对应原始问题的验收：

1. UI 样式按本文视觉规范落地并接近 Raycast Agents 的气质；
2. 任意消息数量下 Composer 完整可见；
3. 时间轴可正常滚动与加载历史；
4. 采用 MyGo 1.0 推荐用法与 Kero 的设计手法（不照抄旧 API）。

## 11. 明确不做

- 窗口 Vibrancy / 毛玻璃 / Liquid Glass。
- 侧栏折叠 / 窄图标轨道（v1 只保留 `ui.Sidebar` 展开态；若以后要做，
  整体替换为自绘侧栏）。
- 新会话 / 会话列表（沿用 `desktop-app.md` 的统一时间轴模型）。
- 把 `botler-home` 页面原生化，或不改动 WebUI 外壳结构。
- 渠道筛选条：不同 IM（Telegram / WeChat / Desktop / CLI / Scheduler）
  视为同一渠道，不提供按来源过滤/筛选。
- 新增模型选择器交互（模型仅展示 provider/model chip，选择仍由后端配置
  决定）。
