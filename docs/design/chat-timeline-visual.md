# Chat 时间线视觉方案

状态：已实施（T1–T4）；T5 渠道筛选条（§4.7，P2）**不做**——不同 IM
作为一个渠道，不按来源筛选（见 §13）。
本文是 [`desktop-ui-implementation.md`](./desktop-ui-implementation.md)
第 5 节（"Chat 视觉细节"）的深化方案，只解决一个问题：**让 Chat 页读起来
像一条时间线，而不是一列聊天气泡。**

## 1. 现状与问题

当前 `chat.go` 的实现：

- 每条消息一个 `ui.List` row，消息之间只有日期分隔（居中灰字），没有
  任何纵向结构；
- 用户消息右对齐成卡片，Assistant 回复左对齐文档流，两者之间没有视觉
  关联，看不出"这是一轮对话"；
- `messageMeta` 在用户消息和 Assistant 回复上各渲染一遍，同一条轮次
  （`source · project · time`）被重复显示；
- 时间只在 meta 行里以 `15:04` 出现，没有时间轴的"刻度"感——每条消息没有
  自己的时间锚点，日期分隔之外的时刻信息全靠 meta 行承载；
- 消息来自 Telegram / 微信 / 桌面 / CLI / 调度器，但渠道只是一个纯文本
  片段，跨渠道的那条"统一时间线"完全看不出来；
- 滚动到顶要手动点 "Load older messages"，顶部没有"现在是哪天"的指示。

结论：缺的不是配色，而是**结构**——缺刻度、缺分组、缺锚点、缺渠道标识。

## 2. 目标与非目标

目标（对应 `desktop-app.md` 的"统一时间轴"模型）：

1. 一眼看出"这是一条按时间排列的记录流"，而不是聊天气泡列表；
2. 一眼看出**哪些消息属于同一轮对话**（同一个 task）；
3. 一眼看出消息**来自哪个渠道**、属于**哪个项目**；
4. 随时知道"我现在看到的是哪一天、哪一段时间"；
5. 向上滚动连续加载历史，向下有新消息时跟随到底。

非目标：

- 不改后端时间线协议（`internal/conversation` 与 `internal/desktopclient`
  的 `TimelineItem` 一行不改）；
- 不引入会话列表 / `New Chat`；
- 不做消息操作菜单（复制、重新生成）以外的富交互，本期只放复制；
- 不做虚拟化以外的渲染方案（继续用 `ui.List`）。

## 3. 设计原则

| 原则 | 含义 |
|---|---|
| 刻度优先 | 每一行消息都挂在一个时间刻度上（左轨），而不是把时间塞进 meta 行 |
| 轮次成组 | 同一 task 的消息在视觉上被"脊线"连成一个块，块之间断开 |
| 文档流优先 | 正文按 transcript 排布（全部左对齐），不做右对齐气泡 |
| 信息不重复 | 渠道 / 项目 / 时间只在**轮次首条**出现一次 |
| 轻量 | 只用 1px 细线 + 小圆点表达结构，不加重阴影、不用大色块 |

## 4. 视觉规范

### 4.1 行结构

```text
┌────────┬──────────────────────────────────────────────┐
│ 09:24  │  ✈ Telegram   ·  [notes]              (轮次头) │
│   │    │  ┌────────────────────────────────────────┐  │
│   ●    │  │ 今天帮我把上周的笔记整理成待办清单      │  │  ← 用户消息（卡片）
│   │    │  └────────────────────────────────────────┘  │
│   │    │  Assistant 正文（Markdown 文档流）              │
│   │    │                                              │
└────────┴──────────────────────────────────────────────┘
         ↑ 左轨：时间刻度 + 脊线 + 节点
```

- 左轨宽 **56 DIP**：`[时间 40 右对齐][间距 8][节点列 16]`；
- 时间用 **等宽数字**（`s.FontFeatures("tnum")`），11px，`textFaint`；
- 刻度只在**轮次首条**显示时刻；轮次内后续消息的刻度留空（同一轮次
  共享一个时刻），避免每行重复时间；
- 节点：用户 = 8px 实心 sky 圆点（`laneSky`）；Assistant = 8px 空心
  （jade 描边、透明底，`laneJade`）圆点；
- 脊线：1px `Palette.Border` 竖线，位于节点列中心；**同一轮次内连续**，
  轮次之间断开；跨天也断开；
- 正文列最大宽度 840，水平居中（沿用 `chatColumnStyle`）。

### 4.2 轮次头（turn header）

只在轮次首条消息上出现一次：

```text
[渠道图标] Telegram   ·  [notes]
```

- 渠道图标 + 名称：Telegram / WeChat / Desktop / CLI / Scheduler；
  未知渠道只显示名称；
- 项目名：`notes` 形式的 chip（浅底 + 细边），底色/描边/文字取项目名
  哈希对应的 lane 色（`projectLane`），同一项目颜色稳定；没有项目则不显示；
- **不含时间**：时间只在左轨刻度出现一次，避免同一时刻显示两遍（§3
  "信息不重复"）。

### 4.3 日期分隔

- 分隔线两侧留白，中间居中小字：`Today` / `Yesterday` / `Monday, Jan 2`，
  右侧跟计数 `· 24 messages`；
- 颜色 `textFaint`，不加粗线（沿用现设计稿），但两侧用 1px `Border`
  短横线延伸到内容列边缘，强化"刻度"感；
- 分隔线**不占用**左轨（分隔当天时脊线断开）。

### 4.4 置顶日期轨（pinned day rail）

消息列表上方固定一条 26 DIP 的窄条，滚动时显示"当前视口顶部那条消息
属于哪一天"：

```text
Today · 24 messages                    (滚动后才出现)
```

- 视口顶部就是第一天的第一条消息时隐藏（不浪费空间）；
- 宽度与正文列对齐，`textFaint` 11px；
- 出现时带 1px 底边（`Border`），滚动到别的日期时文案跟着变。

实现：每次 `ui.AfterFrame` 读 `list.Visible()` 的首行 → 换算日期 → 写入
一个 `*ui.Signal[string]`。

### 4.5 "跳到最新"药丸

滚动离底时，在消息区右下角浮出一个药丸按钮：

```text
                              [↓ Jump to latest]
```

- 位置：消息区容器内 `s.Position(s.Absolute)`，`Right(24)`、`Bottom(16)`；
- 显隐：`!list.AtEnd()`（MyGo 自带 `AtEnd()` 绑定式判断；它不依赖
  `FollowEnd`，现有手动 `followStream` 下同样有效）；
- 点击：`list.ScrollToEnd()`。列表回到末尾后，现有 `followStream` 的
  "最后一行可见就跟随"条件自然成立，无需额外状态。
- 备选：把 `followStream` / `scrollLatestOnce` 整体换成 `FollowEnd()` +
  `FollowAnimation(ui.Smooth)`，可省掉两处手写逻辑；本期不做（会牵动
  `TestChatInitialScrollIsOneShotAndDoesNotSnapBack` 等现有断言）。

### 4.6 悬停操作

每条消息都有复制按钮：轮次首条在轮次头右侧，其余消息在正文下方右侧；
默认隐藏，悬停或聚焦时显示：

- 复制正文到剪贴板，复制成功给一个 1.5s 的 `Copied` 提示；
- Assistant 回复需在完成且 Markdown 完全淡入（`md.Revealed()`）后才显示，
  避免淡入过程中按钮出现或移动正文；
- v1 只做复制，不做更多（避免误导为可重发）。

### 4.7 渠道筛选条（不做）

**不实现**：不同 IM（Telegram / WeChat / Desktop / CLI / Scheduler）对用户
而言都是同一个渠道，不提供按来源过滤的筛选条。

## 5. 数据模型与派生

服务端 `TimelineItem` 一行不改，客户端派生：

### 5.1 轮次键（turn key）

```go
// turnKey groups the messages of one task. The archive names them
// "<turnID>#user" / "<turnID>#assistant"; desktop-local messages carry
// their task ID directly.
func turnKey(m *chatMessage) string {
    if m.taskID != "" {
        return "task:" + m.taskID
    }
    if base, ok := strings.CutSuffix(m.id, "#user"); ok {
        return "turn:" + base
    }
    if base, ok := strings.CutSuffix(m.id, "#assistant"); ok {
        return "turn:" + base
    }
    return "msg:" + m.id
}
```

- 空 `taskID` 且 ID 无后缀（历史归档早期数据）→ 退化为单条一轮，不报错；
- 服务端 `Turn.TaskID` 已存在，所以绝大多数消息天然可分组。

### 5.2 行内判定

`messageRow(message, row)` 里用 `row.Index()` + `a.messages.Peek()` 做 O(1)
判定（与现有日期分隔同样的写法）：

- `turnStart`：本条与上一条的 `turnKey` 不同；
- `turnEnd`：本条与下一条的 `turnKey` 不同；
- `dayStart`：本条与上一条不是同一天。

### 5.3 时间格式

| 场景 | 格式 |
|---|---|
| 左轨刻度 | 恒为 `15:04`（日期由分隔线/日期轨承担） |
| 日期分隔 | `Today` / `Yesterday` / `Monday, Jan 2` |
| 计数 | `· 24 messages`（当天已加载条数） |

`dayLabel` 现有实现补一个 `Yesterday` 分支即可。

### 5.4 不变的部分

- `chatMarkdownOptions`、`markdown.Stream`、流式状态行（`Thinking…`）、
  失败/取消状态行：**全部不动**，只是位置随轮次结构调整；
- 后端协议、缓存、搜索：**不动**。

## 6. 交互

| 交互 | 行为 |
|---|---|
| 向上滚到顶 | 自动加载更早一页（`timelineHasMore` 为真时），保留锚点；顶部的 "Load older messages" 条保留但降级为兜底按钮 + 加载中状态 |
| 向下有新消息 | 仍在底部时跟随（现有 `followStream`）；不在底部时不抢滚动，靠"跳到最新"药丸提示 |
| 悬停消息 | 显示复制按钮 |
| 点击轮次头 | 无操作（v1），但保留为后续"按 task 展开详情"的锚点 |

自动加载的实现：`ui.AfterFrame` 里判断 `list.Visible()` 首行下标为 0 且
`timelineHasMore` 为真 → 调 `loadOlderTimeline()`（带 in-flight 去重标记，
避免重复请求）。现有的 `applyOlderTimeline` 锚点保持逻辑继续生效。

## 7. 实现改动清单

| 文件 | 改动 |
|---|---|
| `cmd/botler-desktop/chat_timeline.go`（新增） | `turnKey`、`dayKey`、`turnStart/turnEnd/dayStart` 判定、相对时间与日期标签、轮次头渲染、日期分隔渲染、日期轨、跳到最新药丸、复制按钮 |
| `cmd/botler-desktop/chat.go` | `messageRow` 改为左轨 + 正文两列；删除 `messageMeta` 在两条消息上的重复渲染；`userMessageView` 从右对齐改为左对齐（transcript）；`chatRowStyle` / `chatColumnStyle` 调整 |
| `cmd/botler-desktop/components.go` | 新增 `railColumn` / `railTime` / `railNode` / `connectorLine` / `turnHeader` / `dayDivider` / `dayRail` / `jumpLatest` 等共享样式与组件 |
| `cmd/botler-desktop/icons.go` | 新增渠道与动作图标：telegram（纸飞机）、wechat（消息气泡）、desktop（显示器）、cli（复用 terminal）、scheduler（复用 calendar）、clock、copy、arrow-down、message-circle |
| `cmd/botler-desktop/app.go` | 新增信号：`topDayLabel *ui.Signal[string]`、`timelineLoading *ui.Signal[bool]`、`copiedMessageID *ui.Signal[string]` |
| `cmd/botler-desktop/layout_test.go` | 新增时间线回归测试（见 §10） |
| `docs/design/desktop-ui-implementation.md` | §5 更新：日期分隔升级为分隔线 + 计数；用户消息由右对齐改为 transcript 左对齐；引用本文 |

**不涉及**：后端任何包、`internal/desktopclient` 协议、`internal/conversation`。

## 8. 实施顺序

- **T1（骨架）**：`chat_timeline.go` 的派生函数 + 左轨结构（时间刻度、
  节点、脊线），轮次头暂时只显示时间。视觉上已经"有轴"。
- **T2（分组）**：轮次头（渠道图标 / 项目 chip / 时间）、轮次内间距、
  日期分隔升级为带计数的分隔线。
- **T3（时间线上下文）**：置顶日期轨、"跳到最新"药丸、自动加载更早消息。
- **T4（打磨）**：悬停复制按钮、计数、无障碍标签、浅/深色对比度。
- ~~**T5（可选）**：渠道筛选条（P2）~~——**不做**（用户确认不同 IM 均
  视为同一渠道，无需筛选）。

每个阶段都带对应单测。

## 9. API 事实核对（已对照 `go.mod` 钉住的 mygo）

`go.mod` 当前是 `v1.0.0-beta.14.0.20261221054018-26888ed3a94c`。下表是
**读模块源码与 `docs/ui` 核对**的结论，没有实际编译运行验证；每一项都
不依赖依赖升级：

| 能力 | 位置 | 结论 |
|---|---|---|
| `List.Header(fn)` | `ui/list.go` | 存在，是原生粘性表头；本文不采用（理由见 §12.2） |
| `List.FollowEnd()` / `AtEnd()` / `ScrollToEnd()` / `FollowAnimation` | `ui/list.go` | 存在；`AtEnd()` 是绑定式读取，可直接喂给 `Disabled` / `ui.Show` |
| `List.ScrollTo(i, align, ...Animation)` | `ui/list.go` | 存在；`ui.Smooth` 定义在 `ui/motion.go` |
| `List.Visible()` / `ContentHeight()` | `ui/list.go` | 存在；`Visible()` 返回上一帧的 `[first, last)` |
| `ListRow.Index()` | `ui/list.go` | 存在；随上方 items 增删自动跟随 |
| `List.RowLabel(fn)` | `ui/list.go` | 存在；用于 §10 的可访问名称。它同时开启"列表有焦点时的首字母跳转"，但列表没有 `Select` 时不取焦点，所以无副作用 |
| `s.Position(s.Absolute)` + `Top/Right/Bottom/Left` | `style/attrs_gen.go`、`docs/ui/layout.md` | 存在；绝对定位子元素脱离父容器流 |
| `s.FontFeatures("tnum")` | `style/attrs_gen.go` | 存在；等宽数字 |
| `Element.PassThrough(v)` | `ui/inputmore.go` | 存在；元素自身不接指针，内部子元素照常接 |
| `ui.AfterFrame(fn)` | `ui/afterframe.go` | 存在；每帧布局后运行，写入信号供下一帧显示，不主动请求帧 |
| `mygo.Clipboard.WriteText(s)` | `modules.go` | 存在，但 `needsApp` 在主线程且 `App` 未初始化时会 **panic** |

由此产生的实现约束：

1. **"跳到最新"药丸**盖在消息区之上，必须 `PassThrough` 之外的可点区域只
   覆盖药丸本身（药丸外层容器 `PassThrough(true)`，按钮自身仍可点）；
   否则它会挡住下层列表的滚轮与点击。
2. **复制按钮**在 `ui.Tester` 里**不能被点击**。`mygo.Clipboard.WriteText`
   先过 `needsApp`：在主线程且 `App` 未初始化时 panic；不在主线程时
   `onMain` 把调用排进主循环并阻塞等待，而 Tester 不驱动这个循环，
   测试会**挂住**而不是报错。测试只断言按钮存在与可访问名称，复制行为
   列为手动验证项。
3. **置顶日期轨**靠 `ui.AfterFrame` 每帧读 `list.Visible()`；`AfterFrame`
   不主动请求帧，所以窗口静止时不产生开销，但也意味着滚动后要等下一帧
   才更新——实现时不要在 `AfterFrame` 里写会触发重排的信号以外的东西。
4. **行内判定用 `row.Index()` + `a.messages.Peek()`**，与现有日期分隔同一
   写法；不要在行函数里 `a.messages.Get()`，那会让每一行都订阅整个列表。
5. **轮次分组假设同一轮次的消息相邻**。`sortChatMessages` 按
   `(createdAt, id)` 排序，服务端给同轮 user/assistant 的是 `TS` 与
   `TS+1`，桌面本地消息同理，所以正常情况相邻。若两条不同轮次落在同一
   毫秒（`TS` 与 `TS+1` 之间插进了别的消息），同一轮次会被拆成两个块——
   这是可接受的降级（不报错、不丢消息），不需要为此改排序。
6. **"当日条数"不要在行函数里现算**：行函数每帧对每个可见行执行，
   读全表是 O(n)。实现时在 `ui.AfterFrame` 里算一次写进信号，或接受
   200 条规模下的 O(可见行数 × n) 开销。

## 10. 验收标准

自动化（`ui.Tester`）：

1. 40 条消息、1180×780 与 920×600：左轨时间文本存在且在同一 x 坐标；
2. 同一轮次的用户消息与 Assistant 回复左轨节点 x 相同、y 递增；不同轮次
   之间无连续脊线（用节点数量与位置断言）；
3. 同一天只出现一次日期分隔文案；
4. 滚到底部后不显示"跳到最新"，向上滚后出现；
5. 向上滚到顶触发一次 `loadOlderTimeline`（用 in-flight 去重标记断言请求
   次数为 1）；
6. 每条消息行有可访问名称（`RowLabel`，形如
   `09:24 Telegram user: 今天帮我…`）；
7. 现有测试全部通过（`layout_test.go` 的 composer 可见性、滚动锚点、
   初始滚动一次性等断言不得回归）。

手动验证：

- 浅/深色下左轨与分隔线的对比度可读；
- 连续 20 轮对话后左轨连续、轮次分组正确、无重复 meta；
- 流式回复时 Assistant 行在轮次内、节点与状态行位置稳定；
- 跨天消息的分隔与置顶日期轨切换正确。

## 11. 与现有设计稿的差异（需更新 `desktop-ui-implementation.md`）

| 位置 | 现状 | 本方案 |
|---|---|---|
| §5 日期分隔 | "居中小字，两侧留白，不加粗线" | 保留小字，增加两侧 1px 短横线与当日计数 |
| §5 用户消息 | "右对齐，Surface 卡片" | 改为 transcript 左对齐（与左轨时间刻度对齐），仍是 Surface 卡片 |
| §5 Assistant | "左对齐文档流" | 不变，纳入轮次块内 |
| §5 meta 行 | 每条消息上方都有 meta | 合并为轮次头，每轮一次 |
| §5 空状态 | 图标 + 标题 + 说明 | 不变 |

## 12. 已评估的备选方案

1. **每个轮次一行（而非每条消息一行）**：把用户消息和它的回复合并成
   一个列表项，行内画连线。优点是分组天然成立；缺点是长回复使单行极高，
   虚拟化测量成本上升，且流式增长与行高测量耦合（MyGo 对超高行有
   `virtualMaxRows` 上限），风险高于当前方案。**不采用**，除非后续实测
   虚拟列表在长回复下有性能问题。
2. **用 `ui.List.Header` 做日期分组**：MyGo 原生支持粘性表头（钉在列表
   顶部）。但 `Header` 只能标"哪一项是某段的开头"，而我们的行是消息、
   段是轮次，日期不与行一一对应；且它固定的是"最近的分段头"，无法表达
   "当前视口顶部是周几"。**不采用**，改用自绘日期轨。
3. **保留右对齐用户气泡**：视觉节奏更强，但时间刻度在左、用户在右，两者
   距离远，"一条消息一个刻度"的对应关系被削弱。**不采用**，除非用户更
   偏好聊天感而非时间线感。
4. **真正的"物理时间轴"**（等距刻度、事件点）：适合事件流，不适合
   对话（对话时长不可比）。**不采用**。

## 13. 需要确认的两点

1. **用户消息是否接受改为左对齐 transcript**（§12.3）——这是本次改动中
   视觉冲击最大的选择。
2. ~~**渠道筛选条是否进 v1**（P2）~~——已确认**不需要**：对不同 IM
   （Telegram / WeChat / Desktop / CLI / Scheduler）都视为同一渠道。

## 14. 尚未验证的前提

以下三点写进了方案但我没有数据支撑，实施前应确认：

1. **历史归档里 `Turn.TaskID` 的填充率**。§5.1 的回退路径（ID 后缀 → 单条
   一轮）保证不报错，但如果老数据大多没有 `taskID` 且 ID 不带
   `#user`/`#assistant` 后缀，轮次分组会退化成"每条消息一个块"，左轨
   脊线几乎不连续。需要在真实归档上跑一次 `turnKey` 统计。
2. **`source` 的实际取值集合**。代码里只见到 `desktop`、`telegram`、
   `wechat`、`scheduler`、`cli`；`timelineSource` 会回退到归档 state 的
   `Source`，可能有别的值。图标映射对未知值只显示名称，不会崩。
3. **一天内的消息条数**。§4.3 的"当日计数"和 §4.4 的日期轨假设一天
   几十条量级；如果单日可达上千条，计数信息价值下降，可去掉。
