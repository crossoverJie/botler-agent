# 全面对标 Mojian 的桌面端布局方案

状态：已实施（2026-12-23）。本文是
[`desktop-ui-mojian-borrow.md`](./desktop-ui-mojian-borrow.md) 之后的布局专项：
把 `cmd/botler-desktop` 的**页面布局容器**（主窗口与设置窗口）在几何、层次和对齐上
全面对标 Mojian（`/Users/chenjie/Documents/dev/github/mygo-demo/mojian`），
不改后端协议、不改 Botler 的品牌配色（暖纸底 + `#2568BE` accent）。

## 1. 现状差距

### 主窗口（`cmd/botler-desktop/view.go`）

- 根结构是 `Row[ 侧栏(全高、平铺底色 + 1px 右边框) | Column[顶栏 + 页面 + 状态栏] ]`：
  顶栏只在右侧内容区，左侧栏顶部另有一块拖拽占位，顶部和左右没有形成"三段分层"。
- 侧栏是平铺色块，右侧内容是一整块——没有 Mojian 的"独立圆角卡片 + 外间距 + 阴影"。
- Mojian 的结构是 `Column[顶栏 44(通栏) → Row(padding 0/8/8/8, gap 8)[侧栏卡片 | 内容卡片] → 状态栏]`，
  侧栏与内容都是 radius 10、1px CardBorder、双层柔和阴影、`Clip` 裁切的卡片，
  窗口背景是整窗渐变。

### 设置窗口（`cmd/botler-desktop/settings.go`、`settings_table.go`）

- 左侧栏同样平铺 + 右边框：顶部是 `"Settings"` 文本（padding 4,12,8,12）加拖拽块，
  下方是分组列表；主窗口侧栏顶部是拖拽块加 `SidebarSection("Conversation")`。
  两边首项起始 X/Y 不一致——即"设置窗口左上角的 Settings 与主窗口的 Conversation 对齐不一致"。
- 右侧内容多了一条带底边框的自定义 header（标题 + Save 按钮），下方是
  `settingsScroll` + `settingsContent(maxWidth 720)`。
- 设置行是旧式两列表单（`components.go` 的 `formRowStyle/formLabelStyle/formControlStyle`）：
  label 列固定宽 132、右对齐，control 列 maxWidth 380。`BOTLER_CONFIG_DIR` 这类全大写长 key
  在 132 内必然换行。
- 分组是平铺标题 + 横线分隔，不是卡片。
- Mojian 设置窗口：通栏顶栏 44（品牌 + "Settings"）→ `Row(padding 12, gap 12)`：
  - 左侧 rail 卡片宽 216（内含搜索框 + 列表）；
  - 右侧 `Scroll → Column(maxWidth 660 居中, padding 22/24/40/24, gap 20)`；
  - 页面头：20px 粗体标题 + 12.5px 灰色说明；
  - 每个分组：11px 大写 section label + 一张白底圆角卡片，行间内缩 16 的分隔线；
  - 行：`MinHeight 52, Padding 0 16, Gap 16`，左侧 `Grow(1)` 放标题（13px/500）+ 说明
    （11.5px muted），右侧控件 `Shrink(0)` 右对齐；
  - 长路径类信息行：`SingleLine + TruncateStart + MaxWidth 360 + Tooltip`。

## 2. 目标布局

```
主窗口 / 设置窗口（结构完全同构）
┌─────────────────────────────────────────────────────┐
│ 顶栏 44：拖拽区 · 品牌 · 标题 · 状态chip ··· Toolbar   │ ← 通栏，跨过侧栏和内容
├─────────────────────────────────────────────────────┤
│ ╭──────────╮  ╭───────────────────────────────────╮ │
│ │ 侧栏卡片  │  │ 内容卡片                           │ │  ← gap 8
│ │ 圆角 10   │  │ 圆角 10 + 阴影 + Clip              │ │
│ │ …footer  │  │ 页头(标题/副标题/操作) + 页面主体     │ │
│ ╰──────────╯  ╰───────────────────────────────────╯ │
├─────────────────────────────────────────────────────┤
│ 状态栏 24（可选，通栏）                                │
└─────────────────────────────────────────────────────┘
```

## 3. 已确认的决策

| # | 决策点 | 结论 |
|---|---|---|
| 1 | 顶栏与页面标题的归属 | **顶栏只放品牌 + 后端状态 chip + 全局操作**（Refresh / Run Agent / 命令面板）；各页面标题、副标题、页内操作移入内容卡片的 `pageCardHeader`，消除现在顶栏与 Search/Data/Activity 页内重复标题的问题 |
| 2 | 主侧栏宽度 | **对齐 Mojian：238**（原 200）；对应更新宽度断言与最小窗口内容区检查 |
| 3 | 设置入口位置 | **保持现状**：仍在主窗口侧栏底部；只统一其行高与左右 padding，使其与上方导航项左边缘对齐。不搬到顶栏 |
| 4 | 设置左栏搜索框 | **不做**。Botler 设置项不多，设置 rail 不带搜索框（`Words` 字段保留，留给未来） |
| 5 | Save 按钮 | **移到设置窗口顶栏右侧**（`Save` / `Save & reconnect` + `Unsaved changes` 指示），删掉现在设置内容区那条自定义 header |
| 6 | 状态栏位置 | **通栏贴底**（与 Mojian `statusBar` 一致），不再塞在右侧内容列里 |

## 4. 具体改造点

### 4.1 共享容器与 token（`theme.go` / `palette.go` / `components.go`）

- 保持 Botler 现有暖白/蓝强调色不变，只借用 Mojian 的层次结构：新增
  `Card / CardBorder / CardShadow / CardShadowFocus` token（卡片用半透明高光白底，深色补齐对应值），
  不引入 Mojian 的粉紫色系。
- 新增布局常量：`layoutGap = 8`、`contentPadMain = 8`（主窗）、`contentPadSettings = 12`（设置窗）、
  `windowRadius = 10`、`mainSidebarWidth = 238`、`settingsRailWidth = 216`。
- 抽出共享样式/组件：
  - `panelCardStyle`：圆角 10 + 1px 边框 + 双层阴影 + `Clip`；
  - `railCard(...)`：两侧栏共用卡片外壳，含统一的头部槽位高度和首项 x/y 度量；
  - `pageCardHeader`：卡片内页头，替代现在的 `pageHeaderStyle`；
  - `settingCard` / `settingRowFrame` / `settingInfoRow`：替代
    `formRowStyle / formLabelStyle / formControlStyle / formHelpStyle`。

### 4.2 主窗口（`view.go`、`chat.go`、`data.go`、`search.go`、`activity.go`、`terminal.go`）

- 根节点改为 `Column`：先画 `topBarView()`（通栏 44、`bar.Left+16` 左留白、全宽拖拽），
  再是 `Row`（`Padding(0,8,8,8)`、`Gap(8)`、`Align(Stretch)`）放侧栏卡片和内容卡片，
  最后是通栏状态栏。
- `sidebarView`：去掉顶部拖拽占位、右边框和平铺底色，改成 `railCard`（宽 238）；
  导航项、底部 Settings 按钮、后端状态都放在卡片内，统一行高（`RowH 34`）与左右
  padding（`RowPadX 10`），Settings 按钮与上方导航项左边缘对齐。
- `mainColumn` 变成内容卡片：`Grow(1)`、圆角、Clip、阴影；`connectionBanner` 改成卡片内
  （或顶栏下）的圆角条，不再用通栏 border-bottom 硬切。
- 页头去重：顶栏去掉 `pageTitle(a.nav)`，各页面标题/副标题/页内操作走 `pageCardHeader`
  （Chat 与终端补轻量页头；终端标题 "Local Agent" 及其副标题也在此页头中）。
- Data 页项目视图内嵌 WebView（`data.go`）：卡片 `Clip` 加圆角后需真机确认四角裁剪与边框生效。

### 4.3 设置窗口外壳（`settings.go`）

- 顶栏与主窗共用同一个 `windowTopBar` 组件：拖拽区 + 品牌 + `"Settings"`；右侧放
  `Unsaved changes`、`Save`、`Save & reconnect`。
- 内容区：`Row(Padding(8, 12, 12, 8), Gap(12))`（顶部与左侧沿用主窗口的 8，保证两个窗口
  左上角首行在同一 X/Y）：
  - 左侧 `railCard`（宽 216）：不带搜索框；去掉卡片内 "Settings" 标题（标题已在顶栏）；
    分类列表与主侧栏的 `Conversation` 使用相同头部度量，保证两个窗口左上角首行在同一 X/Y。
  - 右侧：`ScrollView → Column(MaxWidth 660, 居中, Padding(22,24,40,24), Gap 20)`，
    页面头（分类名 + 分类说明，为每个分类补充 description）+ 各分组卡片列表
    （分组标题与分类名或说明重复时不重复显示）。

### 4.4 设置行重做（`settings_table.go`、`components.go`）

- 放弃"右对齐 label 列 + 控制列"两列表单，改成 Mojian 行式：左侧 `Grow(1)` 是标题 + 说明
  （自然换行），右侧 `Shrink(0)` 是控件，垂直居中。窗口宽度小于 780 时，text/select 行自动
  改为"标题在上、控件在下"的堆叠布局；action 行统一为按钮组在说明下方，避免窄窗挤压标题。
- `BOTLER_CONFIG_DIR` 换行问题随之消失：标题是左侧自由宽度的第一行，控件（TextInput 固定
  宽约 240–280、单行）在右侧；路径类行采用 `mono` 样式并配完整值 Tooltip。
- `settingInfo` 行改成 Mojian 的 `InfoRow`：左标题、右值右对齐、
  `SingleLine + TruncateStart + MaxWidth 360 + Tooltip`。
- `settingAction` 按钮组放右侧控件区；一行放不下时（如 Start / Stop / Restart 三按钮，
  680 最窄窗口）允许换行或堆叠在标题下方，避免挤压标题列。
- `Wide` 自定义行（System prompt 文本域、备份列表、微信二维码）作为卡片内的整宽 body，
  padding 16。
- 下拉/输入控件宽度统一到一组常量；switch 行与 Mojian 一致，控件右对齐。

## 5. 测试与基线

- 现有测试需按新布局更新：
  - `TestSidebarUsesBotlerWidthAndBackground`：像素断言（平铺色 `#ECEEE8`/`#141718`）和
    宽度 200 断言改为新卡片 token 与 238 宽。
  - `TestSettingsFitsMinimumWindowWithSidebar`、`TestTopBarUsesCompactToolbarButtons`
    等边界断言按新布局复核。
  - `golden_test.go` 四张基线截图（`testdata/golden/*.png`）用 `MYGO_UPDATE_GOLDEN=1` 重新生成。
- 新增回归测试：
  - 顶栏横跨整个窗口宽度；侧栏卡片与内容卡片之间有 8 gap 且都带圆角/裁剪。
  - `BOTLER_CONFIG_DIR` 标题单行渲染（bounds 高度不超过单行行高）。
  - 设置页所有行标题左边缘 X 一致、右侧控件右边缘一致。
  - 主窗口侧栏首项与设置窗口侧栏首项 Y 一致。
  - 680×500 最小设置窗口下所有行不溢出。

## 6. 实施顺序

1. token + 共享卡片/侧栏/页头组件（`theme.go` / `palette.go` / `components.go`）
2. 主窗口壳：通栏顶栏 + 左右卡片 + 通栏状态栏（`view.go`）
3. 设置窗口壳：通栏顶栏（含 Save）+ rail 卡片 + 660 内容列（`settings.go`）
4. 设置行重做（`settings_table.go` + `components.go`）
5. 各页面页头与内边距收口（`chat.go` / `data.go` / `search.go` / `activity.go` / `terminal.go`）
   + 测试/基线更新

## 7. 状态信息去重（后续调整）

侧栏底部和设置 rail 底部原先各有一行 `● Connected · model`，与顶栏的
`App backend · Connected · model · version` 重复。调整后：

- **连接状态只出现在主窗口顶栏 chip**：`● App backend · Connected`（离线为 `Backend · Offline`、
  连接中为 `Backend · Connecting`）。模型、版本和原始连接详情只放在 chip 的 Tooltip 与无障碍
  标签里，并对其中的重复片段（如 `connDetail` 里的 `2.0.2 · provider/model`）做去重。
- **主窗口侧栏底部**只保留 `Settings` 入口，不再显示连接状态。
- **设置窗口**的 rail 不再有底部状态行；连接相关状态仍在 `Backend` 页的 Status / Details 行。
- 模型名在发起对话的地方展示：composer 的 model chip；可选的底部状态栏开启时也会显示连接
  状态、版本、模型和 token 统计。

`Backend` 页原来的 `Current backend` 分组（`Status` + `Details` 两行）也已移除：`Status` 重复了
顶栏 chip 的连接状态与 `connDetail`，`Details` 里的版本、当前模型和 provider 数重复了
`Backend Config` 页的 Primary model / Providers 以及顶栏 Tooltip。设置窗内操作的结果由
toast（`Connected` / `Saved` / `Backend running` 等）和按钮的可用状态反馈。
