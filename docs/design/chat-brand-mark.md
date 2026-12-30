# 对话框里的品牌标识（Botler logo）方案

状态：已实现（2026-12-23）。目标：把 Botler 的猫 logo 放进聊天界面，让"这是 Botler"在
对话框页、空状态和每条回复上都有清晰的视觉归属，同时不破坏现有时间线的文档流与留白。

参考当前实现（`cmd/botler-desktop/`）：

- `view.go` `topBarView()`：顶栏左侧直接是 `pageTitle("chat")` 的文字 `Chat`，左边除了
  红绿灯安全区没有任何标识；
- `chat.go` `chatEmptyState()`：空状态用通用 `icons.chat` 气泡图标；
- `chat_timeline.go` `turnHeaderView()`：一轮对话的开头显示渠道图标 + `Desktop`/`Telegram`/
  `WeChat` + 项目 chip；`assistantMessageView()` 只渲染状态、正文和图片，**没有任何 Botler
  的身份标识**，所以看起来"只有用户消息有来源（Desktop），回复像凭空出现"；
- 资源：`assets/botler-agent-icon-{16..1024}.png` 是满幅圆角 logo；`assets/macos/` 是
  macOS Dock 网格版本（带 102px 透明留白，**不适合**放进界面内，会显得很小）。

## 1. 目标与非目标

目标：

1. 对话框页面顶栏的 `Chat` 左侧有品牌 logo，页头不再空旷；
2. 对话流里 Botler 的回复有明确的身份（logo + `Botler`），与用户消息的渠道身份
   （`Desktop` / `Telegram` / `WeChat`）形成对称；
3. 空状态使用 logo 代替通用气泡图标；
4. 统一从同一套资源派生界面用小图，不引入新依赖、不改后端协议。

非目标：

- 不改时间线分组 / 后端 `TimelineItem` / 滚动与虚拟化逻辑；
- 不把 logo 放到左侧 8px 的时间轴节点上（太小，会糊成一团色块）；
- 不在每条用户消息上重复放 logo（用户身份是渠道，不是 Botler）；
- 不做欢迎页插画、启动闪屏或图标动画；
- 不在应用内使用 `assets/macos/` 版本（那是给 Dock/Cmd+Tab 的网格留白图）。

## 2. 界面上的四个落点

### 2.1 对话框顶栏（必做）

`topBarView()` 里，仅 `Chat` 页（以及本地 Agent 打开时）在 `Chat` 左边加一个品牌 mark：

```text
[●红绿灯]  [logo 20] Chat   (● App backend · Connected · ypsx/deepseek-v4-pro · 2.0.2)   ... 工具栏
```

- 尺寸 20×20，圆角 5–6，左边距与现有 `b.Left+16` 对齐，与标题 `Chat` 间距 8；
- 其他页面（Search / Data / Activity）保持纯文字页标题，避免到处都是猫；
- 可加 `Tooltip("Botler")`，但图片本身 `AccessHidden(true)`，避免读屏重复朗读。

### 2.2 空状态（必做）

`chatEmptyState()` 把 `icons.chat` 换成 64×64 的 logo（圆角 14–16，保持轻边框/轻阴影），
标题与说明文字不变。

```text
              ┌────────┐
              │  logo  │  64×64
              └────────┘
        No conversation history yet
  Messages from every personal channel will appear here in one timeline.
```

`emptyStateView` 需要扩展成支持图片标识（新增 `emptyStateMark(bitmap, title, description, ...)`
或给它加一个可选 `*ui.Bitmap` 参数），不改现有多数调用点。

### 2.3 Botler 回复的身份（必做，核心）

两种备选，推荐 **方案 A**：

**方案 A：回复头身份行（不移动正文）**

每条 assistant 消息正文上方加一行（22–24px 高）：

```text
[logo 18]  Botler  ·  Desktop        [项目 chip]        [copy 按钮]
  正文 Markdown……
```

- 左侧：18×18 logo（圆角 4–5）+ `Botler`（12px Medium/TextMuted）+ 群聊归属渠道
  `Desktop`/`Telegram`/`WeChat`（更弱的小灰字，可选）；
- 右侧：项目 chip、复制按钮沿用 `turnHeaderView` 的现有规则与样式；
- 只对 assistant 消息添加；同一轮里多条回复各自有一行身份（或仅第一条，二者布局影响一致，
  建议每条都有，流式"Thinking…"时就能看到是谁在回答）；
- 正文起点与现在完全一致，不破坏"文档流优先"的时间线设计。

**方案 B：独立头像列（更接近聊天软件）**

assistant 回复左侧放 28×28 logo 头像，正文列右移 36px：

```text
[logo 28]  (● status)  ┌ 正文 Markdown……
                       └
```

- 视觉更显眼，但会让 assistant 正文与 user 卡片左边缘不再对齐；时间线左轨 + 头像列 +
  正文会出现三道纵向线，信息密度下降；
- 用户消息若不加头像会显得不对称，加了又偏离现有卡片样式。

结论：推荐 **A**。把 logo 放在身份行里，既补上 Botler 图标，又保持现有的左对齐时间线。

### 2.4 与用户消息身份的对称（随 2.3 一起做）

当前 `turnHeaderView` 在"一轮开头"显示渠道图标 + `Desktop` + 项目 chip；如果这一轮由
用户消息开头，它实际承担的是用户身份行。建议保持现状并明确分工：

| 消息 | 身份标识 | 说明 |
|---|---|---|
| 用户 | 渠道图标 + `Desktop`/`Telegram`/`WeChat` + 项目 chip | 沿用 `turnHeaderView`，仅在轮次首条显示 |
| Botler | 猫 logo + `Botler`（可带渠道小字） | 新增在每条 assistant 消息正文上方 |

这样"Desktop"只在用户消息侧出现、"Botler"身份只出现在回复侧，不再出现"回复没有图标"的观感。
如果希望更简洁，assistant 身份行只放 logo + `Botler`，渠道仍在轮次头/消息元数据里，不重复。

## 3. 资源与渲染

- 在 `cmd/botler-desktop/assets/brand/`（或复用根目录 `assets/`）准备界面用图：
  `botler-mark-20.png`、`botler-mark-24.png`、`botler-mark-64.png`（或直接用现有
  `botler-agent-icon-{24,32,64,128}.png` 满幅版，圆角已烘焙在 PNG 里）；
- 新增 `brand.go`：
  - `//go:embed assets/brand/*` 内嵌，`sync.Once` 解码一次为 `*ui.Bitmap`（用
    `ui.DecodeBitmapScaled`，按显示尺寸 2x 解码保证 Retina 清晰）；
  - `brandMark(bitmap, displaySize, radius)` 返回带圆角、边框、可选的 `ui.Image`；
  - 深色模式下 logo 底色接近深色背景，建议给 mark 加 1px `tokens.Border` 或
    `tokens.PanelBorder` 描边（`s.BorderWidth(1)`），浅色下不加也清晰；
  - 不引入 SVG 路径重绘；logo 定义为光栅图。
- 图片在 `ui.Image` 上需要 `Label`（可访问名）；纯装饰的 mark 设 `AccessHidden(true)` 或
  `Label("Botler logo")`，避免空白图片节点。

## 4. 改动范围（预计）

| 文件 | 改动 |
|---|---|
| `cmd/botler-desktop/brand.go`（新） | 内嵌+缓存 logo bitmap，`brandMark` / `brandAvatar` 辅助函数 |
| `cmd/botler-desktop/assets/brand/`（新） | 界面用 20/24/64/128 PNG（从 master 派生或复用） |
| `cmd/botler-desktop/view.go` | `topBarView` 在 Chat 页标题左侧加 20px logo |
| `cmd/botler-desktop/chat.go` | `chatEmptyState` 换用 logo 标识；可选扩展 `emptyStateView` |
| `cmd/botler-desktop/chat_timeline.go` | `assistantMessageView` 顶部加 Botler 身份行（方案 A） |
| `cmd/botler-desktop/components.go` | `emptyStateView` 支持图片变体或新增 `brandEmptyState` |
| `cmd/botler-desktop/layout_test.go` 等 | 新增 logo 布局/可访问名断言；更新 golden 基线（主窗、设置页不受影响） |

不动：`internal/`、后端协议、时间线数据结构、命令面板、设置页。

## 5. 交互与无障碍细节

- 顶栏 logo `AccessHidden(true)`，页标题 `Chat` 保持 `RoleHeading`；
- 空状态 logo 用 `Label("Botler")`，标题仍是页面的可读开头；
- 回复身份行的 `Botler` 是文本节点，现有行级 `Label`（`messageLabel`）不变，避免读屏重复；
- 流式阶段：回复身份行与 `Thinking…` 同时出现，用户从第一帧就知道是 Botler 在作答；
- 性能：bitmap 在首次渲染时解码一次，之后复用；20px/64px 位图内存可忽略；
- 深色模式：描边保证 logo 不被背景吃掉；浅色模式圆角 logo 与纸张底色保持现有对比。

## 6. 验收

- 截图确认浅/深两套：
  1. Chat 页顶栏 `Chat` 左侧出现 20px logo，与其他控件不重叠、在 `TitleBar` 安全区内；
  2. 空状态显示 64px logo + 原有文案；
  3. 模拟一轮对话（用户 Desktop 消息 + Botler 回复）时：用户侧显示 `Desktop`，回复侧显示
     logo + `Botler` + 正文 + 复制按钮，正文左边缘与现在一致；
- `go test ./...`、`go vet ./...`、`gofmt -l .` 全绿；新增 layout 断言（顶栏 logo rect、
  回复身份行元素、无 untracked reads）；golden 基线更新（如新增聊天有消息的 golden）；
- 不出现 logo 在时间轴 8px 节点上、不在设置页/Search/Data/Activity 页泛化。

## 7. 建议顺序

1. 资源与 `brand.go` 缓存（半小时）；
2. 顶栏 logo + 空状态 logo（半小时）；
3. assistant 身份行（方案 A，半小时）；
4. 测试与 golden 更新（半小时）。

若更喜欢聊天软件式的"左侧大头像"，可以在第 3 步之前先按方案 B 出两张对比截图再定。
