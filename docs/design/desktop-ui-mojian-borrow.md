# 借鉴 Mojian 的桌面端 UI 方案

状态：P0–P2 已实施（2026-12-23），P2 的 OKLCH 主题推导与 chip 菜单未做。参考对象：**Mojian**
（`/Users/chenjie/Documents/dev/github/mygo-demo/mojian`，纯 Go + MyGo 原生绘制的文本编辑器，
v0.7.7；文件树/标签页/终端/Git 页/LSP 等）。本文是
[`desktop-ui-implementation.md`](./desktop-ui-implementation.md) 与
[`desktop-ui-refinement.md`](./desktop-ui-refinement.md) 之后的第四轮方案：**只借鉴
Mojian 在"用 MyGo 把桌面应用做精致"上的工程手法**，不改 Botler 的 chat-first 结构与后端协议。

## 1. 结论

Mojian 值得借鉴的不是某个页面，而是六件"基础设施级"的东西：

1. **一套显式窗口色板**（`theme.Colors` struct + `Panel/PanelSel/Sheet/Shadow*` 语义 token），
   而不是把颜色散落在 `s.LightDark(...)` 全局变量和 `ui.Theme` 字段里；
2. **一套统一的微组件度量**（`internal/app/widgets`：图标按钮 4 档、列表行高 34、分组标题、
   空状态、命令面板 sheet）；
3. **一套克制的动效语法**（`internal/motion`：临界阻尼弹簧入场 + 更快 ease-out 出场，
   可被中途打断，尊重系统"减弱动态效果"）；
4. **Liquid Glass 只给浮层**（命令面板、dialog、popover、toast、banner、标题栏 track），
   列表/卡片保持平面；
5. **表格驱动的设置页**（分类/分组/行/控件类型/搜索词集中声明 + 通用渲染器 + 设置搜索 +
   独立设置窗口）；
6. **Toast/错误条/菜单 的固定约定**（底部居中 toast 2.2s、错误条常驻、菜单 288 宽/34 行高/
   超过 9 行滚动）。

Botler 现状（`desktop-ui-refinement.md` P0–P1 之后）已经有暖纸底、`#2568BE` accent、
五色 lane、两列设置表单和 `ui.Toolbar`，但**没有动效、没有玻璃材质、没有 toast、没有设置
搜索、字号全部硬编码、命令面板仍是 mygo 自带 `command.Palette` 的默认外观、没有视觉回归
（golden）测试**。本方案按"低风险高收益"分 P0 / P1 / P2 三批推进。

## 2. Mojian 可借鉴清单（含出处与 Botler 现状）

| # | Mojian 做法 | 出处 | Botler 现状 | 借鉴级别 |
|---|---|---|---|---|
| 1 | `theme.Colors` 窗口色板 struct（Bg/Card/Panel/Sheet/PanelBorder/PanelSel/Shadow*/Hover/Pressed/Track/TabActive…），`theme.PaintBackground` 画渐变 | `internal/theme/theme.go`、`themes.go` | `theme.go` 是一堆 `s.LightDark` 包级变量 + 直接改 `ui.Theme` 字段 | **完整借鉴**（字段裁剪） |
| 2 | 十个主题由 OKLCH `tone` 推导（`toneTheme`），并做 WCAG AA 对比度兜底 | `internal/theme/tone.go` | 只有浅/深两套固定色，无 appearance 偏好 | **部分借鉴**：先做 System/Light/Dark，OKLCH 推导留 P2 |
| 3 | 文案尺寸走 `c.Theme().Rem(size/13)`，跟随系统字体缩放 | 各 view | 固定 `s.FontSize(11/12/13/16/20)` | **完整借鉴** |
| 4 | `appearance` 偏好 + `mygo.Theme.SetSource` 到达原生侧；窗口 `BackgroundColor` 用 light-dark 对，避免闪烁 | `internal/app/settings.go`、`window.go`、`ui-shell.md` | `applyTheme(c)` 只改帧内 theme | **完整借鉴** |
| 5 | Liquid Glass 只用于浮层：`theme.Surface` / `TrackSurface`（`plugins/glass`，Reduce Transparency 自动回退不透明） | `internal/theme/glass.go` | 浮层用 `overlayShadow` 实色 | **完整借鉴** |
| 6 | 动效语法：Page/Tab/Sidebar/Sheet/Dialog/Backdrop/Banner/Popover/Colors，入场弹簧 160–200ms、出场 ease-out 95–120ms | `internal/motion/motion.go` | 完全没有 transition | **完整借鉴**（API 需按 Botler 的 mygo 版本改写） |
| 7 | 微组件度量：IconButton 4 档（18/22/26/30，glyph 12/13/16/17）+ `ButtonBase` 保焦点/角色；`SectionLabel`（10pt uppercase 650）；`EmptyLine`；`EmptyState`（40×40 图标 tile + 标题 + 详情 + 动作）；`RowH 34 / RowPadX 10 / RowTitle 13 / RowDetail 12` | `internal/app/widgets/chrome.go`、`bridges.go` | `components.go` 有 toolbarButton/iconButton，但尺寸与焦点语义不统一 | **完整借鉴** |
| 8 | 命令面板即 `CommandDialog` sheet：宽 560、贴标题栏下 78、头部搜索行 48 高、`ShadowDialog`、最大高度 = 窗高 - 56 - 24；fuzzy 打分（边界/连续/前缀加分 + MRU）+ 行内高亮 + 前缀模式 `>` `@` `#` | `internal/app/palette.go`、`fuzzy.go`、`widgets/sheet.go` | mygo `command.Palette`，只列导航 + 项目 + 设置 | **借鉴外观与 fuzzy**；交互能力看 mygo 版本，不够再自绘 |
| 9 | 标题栏 = 44 高单条：左端 track（tab 风格胶囊：后端/项目/模型）+ tab 条 + 右侧 `ui.Toolbar` 图标按钮；`TitleBarHeight` 传同一 44，`c.TitleBar().Left/Right` 让开红绿灯；拖拽带 + 双击缩放 | `internal/app/view.go`、`widgets/chrome.go`、`ui-shell.md` | `topBarView` 52 高，标题 + 模型文本 + Toolbar，无 track/chip | **借鉴**：后端状态/当前项目做成 title bar chip |
| 10 | 设置窗口：独立窗口 + 左 rail（带搜索）+ 右两列表单（label 132 右对齐 / 控件列最大 380 / 说明 11px）；表格驱动（`internal/settings`: Categories/Sections/Rows/Kind/搜索词）+ 通用渲染器；Switch/Segmented/Select；危险操作 inline 二次确认；保存结果用 toast | `internal/app/settingsui/*`、`internal/settings/*` | `settings.go` 536 行堆叠式表单，无搜索，消息常驻 | **完整借鉴** |
| 11 | Toast：底部居中玻璃胶囊，信息 2.2s 自动消失，`toastSeq` 防过期回调，`a.err != ""` 时让位错误条 | `internal/app/toast.go` | 无 toast，状态内联或侧栏底部常驻 | **完整借鉴** |
| 12 | 菜单约定：`MenuSurface` 288 宽、圆角 10、`ShadowFocused` 阴影、header + 34 高 choice（当前项带 ✓ 与 `PanelSel` 底）+ 9 行后滚动；`ui.MenuBase` 复用键盘导航 | `internal/app/widgets/menu.go` | 只用系统原生菜单与命令面板 | **需要时借鉴** |
| 13 | 图标：内嵌 SVG + 统一 stroke 1.75（在 16px 下更纤细） | `internal/icons/`、`internal/assets` | `icons.go` 已是 lucide 1.75 | 已对齐，保持 |
| 14 | 视觉回归：`ui/golden` 设置页截图测试（macOS only，`MYGO_UPDATE_GOLDEN=1` 重录）+ `go tool mygo vet .` UI 生命周期检查 | `internal/app/golden_test.go`、`AGENTS.md` | 只有 `layout_test.go` 的 rect 断言 | **借鉴**（golden 可选、opt-in） |
| 15 | 单实例 + 二次启动把参数交给已有窗口；自更新/签名安装 | `internal/app/launch.go`、`internal/update` | 无（桌面端目前可多开） | 非视觉，**列 P2 可选** |

## 3. 非目标（不照搬）

- **不照搬编辑器的壳**：标签页、分栏 pane tree、拖拽分隔条、文件树、终端 pane、Git 页、
  Vim/LSP、侧栏折叠轨道。Botler 保持"侧栏 + 单主区 + Agent 终端 tab"。Agent 终端已规划
  为 tab，可借用 Mojian 的 tab 条视觉语言（track + 活动 tab 浮面），但不做多 tab 工作区。
- **不做十个主题**：Botler 的品牌色（暖纸 + sky 蓝 + 五色 lane）是产品识别的一部分；
  首期只把 appearance 做成 System/Light/Dark。
- **不做文件图标库、毛玻璃全局背景**：渐变背景保留现有 `gradLight/gradDark/glow`；
  glass 只用于浮层。
- **不改后端与协议**：`internal/conversation`、`internal/desktopclient`、`internal/desktopapi`
  不动；全部改动局限在 `cmd/botler-desktop/` 与对应测试/文档。

## 4. 实施计划

### P0：借"手感"（约 0.5–1 天，改动集中、截图可感知）

目标：窗口从"静态网页"变成"原生桌面应用"。

1. **动效层 `motion.go`**（新文件）
   - 注意 API 差异：Mojian 用较旧的 `ui.ElementTransition`；Botler 钉的 mygo
     (`v1.0.0-beta.14.0.20261221…`) 是**风格级**的 `ui.Animate(&ui.Transition{...})` +
     `s.Enter(...)` / `s.Exit(...)`（见 mygo `ui/transition.go` 顶部注释）。按新 API 重写同样
     的节奏常量：`spring(response)` + `easeOut = ui.CubicBezier(0.22, 1, 0.36, 1)`；
     Page/Sheet/Dialog/Backdrop/Banner/Colors 几组值先落地：
       - 页面切换（chat/search/data/activity）：`s.Enter(s.Y(3), s.Opacity(0))`、
         `s.Exit(s.Y(-2), s.Opacity(0))`，弹簧 190ms，出场 110ms；
       - 命令面板/图片灯箱：Sheet/Dialog 的缩放 + 位移 + 透明度；
       - `connectionBanner`、toast：Banner 弹簧；
       - 悬停/按下/选中底色：100ms `Colors` 过渡（`s.Hover(...)` 里带颜色变化即可）。
   - 键盘焦点环、`ui.List` 行不做位置动画（虚拟化列表避免额外布局开销）。
   - 系统"减弱动态效果"由 mygo 自动降级，无需自写分支。
2. **Toast + 统一提示**
   - 新建 `toast.go`：`a.toast *ui.Signal[toastState]`（文本 + kind + seq）、
     `showToast(text, kind)` 2.2s 后 `win.Update` 清空并校验 `seq`；`ui.Overlay` 底部居中、
     `glass` 胶囊、左侧 7px 圆点（成功用 Success 色）。
   - `settings.go` 保存/测试连接结果、`activity.go`/`data.go` 操作反馈改为 toast；
     错误仍用 `chatError`/banner，toast 在 `err != ""` 时让位。
3. **浮层 Liquid Glass**
   - 新建 `surface.go`：`surface(e, tint)` / `trackSurface(e, tint)` 包装
     `e.Material(glass.Glass{Style: glass.Regular, Tint: tint.Alpha(0.56)})`；
     `plugins/glass` 已在 Botler 钉的 mygo 里。
   - 应用于：命令面板（若自绘）、图片灯箱头部/控制条、toast、`connectionBanner`
     （或保持实色 + 阴影）、侧栏后端状态 chip、顶栏 project/model chip。
   - 保留 `overlayShadow` 给不支持 glass 的平台/回退路径；卡片/列表仍只用 border。
4. **微组件治理（`components.go`）**
   - `iconButton` 改为基于 `ui.ButtonBase()`（自带 focus/Enter/Space/role），四档尺寸
     18/22/26/30，悬停 `SurfaceHover`、按下 `SurfacePressed`；
   - `sectionLabel`（uppercase 10pt/650/Faint）、`emptyState`（40×40 图标 tile + 标题 + 描述 +
     可选动作）、`listRow`（34 高）统一替换各页自制版本；
   - 字号统一改 `c.Theme().Rem(size/13)`（或 `s.Dynamic` + `ui.Current().Theme().Rem`），
     覆盖 `pageTitle/sectionTitle/small*` 与 chat meta。
5. **顶栏 chips**
   - 顶栏高度收敛到 44（与 `TitleBarHeight` 保持一致），左侧页标题保留，模型文本 + 后端状态
     收进一个 `trackSurface` 胶囊（状态圆点 + `provider/model`，点击打开连接详情/复制），
     右侧 `ui.Toolbar` 保持 Refresh/Run Agent/⌘K 三件；标题栏空白处 `DragWindow`，
     红绿灯避让继续用 `c.TitleBar()`。
   - 离线时胶囊变 Warning 色，点击 `retryConnection`。

### P1：借"结构"（约 1–2 天，设置页与命令面板）

1. **设置窗口重做（表驱动 + 搜索）**
   - 新建 `settings_table.go`：`settingRow{cat, section, title, detail, kind, key, words}`，
     `kind ∈ {text, secret, toggle, segment, select, action, info}`；后端配置、Agent、
     路径、WeChat、备份、关于分别成组。渲染器 `renderSettingRow` 只读表 + 绑定 `a.sf*`，
     消除 500 行手写表单。
   - 左 rail 分类 + 顶部 `ui.SearchField`；搜索关键词同时匹配分类、行标题与 `words`；
     命中项高亮分组标题，切页自动展开（参考 Mojian `settingsIndex`）。
   - 两列表单沿用 refinement P1 的几何（label 132 右对齐、控件列 max 380、说明 11px）；
     布尔用 `ui.Switch`，2–3 选项用 `ui.Segmented`；所有 `card` 包裹去掉。
   - 保存语义拆分：**即时生效项**（外观/字体/打开行为/桌面偏好）改动即写 profile；
     **需重启后端项**（环境变量/端口/模型配置）保留 `Save` 主按钮（连接相关设置变化时保存即重连）+
     未保存脏标记（`●`）显示在分组标题旁；危险操作（清空日志/删除备份/重置配置）改为
     行内二次确认（Mojian `ResetAsk` 模式）。
   - 设置窗口 `TitleBarHeight: 44` 与主窗一致；`c.TitleBar().Left` 留出红绿灯。
2. **命令面板升级**
   - 先查 mygo `ui/command.Palette` 在 Botler 钉版本上的可定制点（宽度/位置/行高）。
     不够则照 Mojian 的 `CommandDialog` 自绘：宽 560、贴标题栏下 78、48 高压搜索行、
     `surface(glass)`、`ShadowDialog`、空结果 `EmptyLine`。
   - 模糊打分照 `fuzzy.go` 实现（精确子串 > 前缀 > 连续 > 边界，扣起始位置与长度惩罚），
     高亮命中字符；最近使用项 MRU 前置（存 profile）。
   - 命令集扩充：各页面、设置子页、数据项目、切换主题/外观、打开 Agent 终端、
     `Reconnect`、复制当前会话 ID；前缀 `>` 只留命令、无前缀同时搜命令 + 项目。
3. **主题 token 收敛**
   - 新建 `palette.go`：`type windowColors struct{ Bg, BgTop, BgMid, Sidebar, Surface, SurfaceHover,
     SurfacePressed, Card, CardBorder, Panel, PanelBorder, PanelSel, Text, TextMuted, TextFaint,
     IconMuted, Accent, AccentSoft, Danger, Warning, Success, Hover, Pressed, Track, TrackBorder,
     TabActive, TabInactive, Shadow, ShadowDialog }`，用 `s.LightDark` 生成两份；
     `newBotlerTheme` 只负责把其中一部分映射到 `ui.Theme`。`theme.go` 现有散落变量全部迁入，
     组件不再直接引用 `s.Palette.*` 之外的裸色值。
   - `appearance` 偏好（`system|light|dark`）落 profile：`applyTheme` 读偏好 →
     `c.Theme().Dark` 决定色板；同时 `mygo.Theme.SetSource` 通知原生侧，窗口
     `BackgroundColor` 用 light-dark 对（需看 mygo `WindowOptions.BackgroundColor` 是否支持
     `light-dark()`），消除启动闪白。
   - 新增 `theme_test.go` 断言：深浅两套 token 齐全、选中/悬停/禁用对比度 ≥ AA、
     Rem 字号单调。

### P2：按收益补（0.5–1 天 + 可选）

1. **可选状态栏**（24px，默认关）：左后端状态 · 版本；右模型、token 用量、当前项目；
   hover 行高亮，点击复制/打开 Activity。仿 Mojian `statusbar.go`，放在 `mainColumn` 最底。
2. **视觉回归**：`golden_test.go` 用 mygo `ui/golden` 录设置页/Chat 空态/命令面板在
   1180×780 浅/深下的截图（macOS only，环境变量触发），CI 只跑 rect 断言；本地发 PR 前
   用 `MYGO_UPDATE_GOLDEN=1` 更新。
3. **菜单约定**：如果顶栏 chip 增加下拉（切换项目/模型/主题），统一 `menuSurface`
   （288 宽、34 行、9 行滚动、当前项 ✓ + `PanelSel`）。
4. **主题推导（可选）**：把一个强调色集用 OKLCH `tone` 推导出两套纸面色阶，替代手调色值；
   不新增主题数量。
5. **单实例交接（可选，非视觉）**：二次启动把参数交给已有窗口。涉及平台行为，单独立项。

## 5. MyGo 版本与 API 注意事项

- Botler 当前钉的是 `v1.0.0-beta.14.0.20261221…`（`26888ed3a`），比 Mojian 的 `v0.11.1`
  更新；**不能照抄 `ui.ElementTransition`**，请用风格级 `ui.Animate(&ui.Transition{...})`
  与 `s.Enter(...)` / `s.Exit(...)`。`plugins/glass`、`c.Theme().Rem`、`ui.ButtonBase`、
  `mygo.Theme.SetSource` 已在 Botler 的 mod cache 中确认存在。
- 升级 mygo 后先跑 `go tool mygo vet .`（UI 生命周期检查：view 内不得保存元素/起 goroutine）
  与 `go tool mygo migrate-ui .`（预览 API 迁移）。
- 严格遵循 `ui-shell.md` 的约定：只在 UI 线程改状态；慢操作不放在 view 里；有状态控件的
  `Key/Bind/FocusBind` 要稳定；后台结果经 `win.Update` 回到视图。

## 6. 验收

- 固定 1180×780 / 1440×900、浅/深色，各截 before/after 图放 PR。
- 页面切换、命令面板、toast、banner 有可见但克制（<200ms）的动效；系统开
  "减弱动态效果"后仅保留透明度淡入淡出。
- 设置页在任何窗口高度下无裁切、无卡片嵌套；搜索能定位到每个开关并切到对应分类。
- 命令面板能用键盘完成所有命令；命中字符高亮；空结果有安静提示。
- `gofmt -l .` 空、`go vet ./...`、`go test ./...` 全绿；`cmd/botler-desktop` 新增
  token/layout/toast/命令面板的测试；不引入新第三方依赖（仅 mygo 既有包）。
- 不改后端协议；离线/重连/Chat 时间线/图片附件/Search/Data/Activity 回归通过。

## 7. 建议顺序

1. 先做 **P0**（motion + toast + glass + 微组件 + 顶栏 chips）：一两天内"手感"一档，
   不改页面结构、不动设置逻辑。
2. 评审后再做 **P1**：设置页表驱动重做 + 设置搜索、命令面板自绘/扩展、token 收敛。
3. **P2** 逐项按收益取舍：状态栏与 golden 优先；主题推导、菜单、单实例按需。

## 8. 实施记录（2026-12-23）

P0 与 P1 已按本文落地，全部改动在 `cmd/botler-desktop/` 与 `internal/desktopclient/profile.go`：

- **动效** `motion.go`：页面切换（`page:`/`terminal:` 键控的 Enter/Exit）、命令面板 sheet、图片灯箱
  dialog、toast/banner 弹簧；hover/press/选中底色 100ms `Colors` 过渡；`s.Enter`/`s.Exit` 按
  Botler 钉的 mygo 风格级 `ui.Animate(&ui.Transition{...})` API 实现。
- **Toast** `toast.go`：`toastState{text, kind, scope, seq}` 信号 + 2.2s 定时器（`win.Update` 上校验
  `seq`）；`showToast`/`showToastSuccess`（主窗）与 `setSettingsStatus`（设置窗，scope 隔离，
  保留 `settingsStatus` 信号供后端状态行和测试读取）。活动日志清理成功、项目重载、外观切换
  已接入 toast；`connection.go` 的状态消息统一经 `setSettingsStatus`。
- **Liquid Glass** `surface.go`：`surface` / `trackSurface` 用于命令面板、图片灯箱、toast 与
  顶栏状态 chip。
- **微组件** `components.go`：`iconButton`/`toolbarIconButton` 改为 `ui.ButtonBase`，图标按钮
  18/22/26/30 四档；新增 `sectionLabel`、`rem()` 字号缩放并接管全部固定字号；空状态改为
  40×40 accent tint 图标 tile；banner 带入场/出场动效。
- **顶栏** `view.go`：高度 44（`titleBarHeight`），新增 `backendChipView`（状态圆点 + 连接标签
  + detail/model，玻璃 track chip，信息性非按钮）；侧栏底部状态压缩为单行。
- **主题 token 与 appearance** `palette.go`：`windowTokens` 语义色板（含 `Panel`/`PanelSel`/
  `Sheet`/`Track`/`Backdrop` 等），`newBotlerTheme` 从 token 生成；`Profile.Appearance`
  （`system`/`light`/`dark`，默认 `system`），`mygo.Theme.SetSource` 在首次建窗前和设置变更时
  下发；窗口 `BackgroundColor` 使用 `light-dark(#F6F7F4, #0F1112)`；设置页新增 Appearance 分类，
  修改后立即保存并生效。
- **设置页** `settings_table.go` + `settings.go`：所有分类/分组/行集中声明，通用渲染器
  按 `settingKind`（text/toggle/select/action/info/custom，custom 可 wide）绘制；头部显示
  `Unsaved changes` 脏标记；移除侧栏常驻状态文本（改 toast + “Current backend”状态行）。
  原 P1 的 `ui.SearchField` 设置搜索及 `Words` 搜索词已按用户意见移除（设置项不多，搜索框
  反而占位置），对应 `settingsQuery`、搜索索引与测试一并删除。
- **命令面板** `command_palette.go`：自绘 `DialogBase` sheet（宽 560、距顶 78、48 高搜索行、
  Liquid Glass、`shadowDialog`），子序列模糊打分（连续/词边界/前缀加分）、最近使用 MRU
  加权、Up/Down/PageUp/PageDown 与 Enter/Esc 键盘导航、`ui.List` 选中态。**未做命中字符
  行内高亮**（单 Text 节点保可访问名称与 `HasText` 测试语义），选中行用 `PanelSel` 底色区分。
- **测试**：`theme_test.go`（token 成对、核心对比度 AA、appearance 映射）、
  `command_palette_test.go`、`settings_search_test.go`、`toast_test.go`；
  `internal/desktopclient/profile_test.go` 增加 `appearance` 默认与往返断言。

P2 同日实施：

- **可选状态栏** `view.go`：`Profile.ShowStatusBar`（默认关，settings › Appearance 里开关，立即保存生效）；
  24 DIP 底部条左侧显示连接状态圆点 + 短状态 + 后端版本，右侧显示当前模型（点击复制并 toast）、
  token 总计、当前 Data 项目名与 "Activity" 入口（打开 Activity 页）；样式走 `statusBarStyle`/
  `statusBarButtonStyle`。
- **Golden 截图测试** `golden_test.go`：设置外观页、命令面板、主窗状态栏三张基线在图
  `testdata/golden/`；仅 darwin 且 `BOTLER_GOLDEN=1` 时比较，`MYGO_UPDATE_GOLDEN=1` 重录，
  CI 默认跳过（`ui/golden` + 4/255 通道容差）。
- **单实例交接** `main.go`：`mygo.App.RequestSingleInstanceLock()`；二次启动把参数交给首个实例
  （`OnSecondInstance` → `RunOnMain(showMainWindow)`）后直接退出。
- **模型名称可见性修复**：顶栏 `trackChip` 单独展示 `provider/model`（不再被版本号拼进
  `connDetail` 后被 260px 省略裁掉），侧栏底部单行显示 `Connected · provider/model`，
  输入框 composer 常驻模型 chip（离线或无模型时保持原行为）；设置页 backend-config 的
  Primary model / Providers 保持可见。新增 `status_bar_test.go` 覆盖三处可见性与状态栏。

**未做**：chip 下拉菜单（当前没有用到菜单的 chip，约定留在 §4 P2.3）、OKLCH tone 主题推导
（可选；现有 token 已通过对比度测试）。
