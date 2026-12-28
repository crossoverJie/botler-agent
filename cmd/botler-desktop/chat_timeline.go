package main

import (
	"strconv"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The chat timeline draws a rail on the left of the messages: the time of
// a turn, a node per message and a spine joining the messages of one
// turn. The turn header names the channel and the project once, and a
// divider separates the days.
//
// Everything here is derived on the client: the server's timeline items
// stay as they are, and the grouping is read off the task IDs and the
// archive's own turn IDs.

const (
	// railWidth is the width of the rail: the time, then the axis.
	railWidth = 56
	// railTimeGap is the room between the time and the axis.
	railTimeGap = 8
	// railMessageGap is the room between the rail and the messages.
	railMessageGap = 12
	// axisWidth is the width of the axis the nodes sit on.
	axisWidth = 12
	// nodeSize is the size of a node on the axis.
	nodeSize = 8
	// railLead is the room above a node, where the spine of the message
	// above it reaches it.
	railLead = 8
	// spineInset is where the spine stands in the axis: under the middle
	// of a node.
	spineInset = 5.5
	// railOffset is where the messages start, from the left of a row.
	railOffset = railWidth + railMessageGap
	// contentWidth is the width of the messages themselves.
	contentWidth = 840
	// timelineWidth is what the rail and the messages take together.
	timelineWidth = railOffset + contentWidth
	// turnHeaderHeight is the height of the line naming a turn, which the
	// first node of the turn stands beside.
	turnHeaderHeight = 24
	// messageGap is the room under a message that goes on in its turn.
	messageGap = 8
	// turnGap is the room under the last message of a turn, where the
	// spine stops.
	turnGap = 26
	// dayRailHeight is the height of the strip naming the day in view.
	dayRailHeight = 26
)

var (
	// timelineColumnStyle holds the day divider of a message and the
	// message itself, centered in the list's width.
	timelineColumnStyle = s.Of(s.Width(s.Fill), s.Padding(0, 18), s.Align(s.Center))
	// timelineRowStyle holds the rail and the messages side by side. The
	// rail stretches to the height of the message, so the spine of a turn
	// reaches the node of the next message of it.
	timelineRowStyle = s.Of(s.Width(s.Fill), s.MaxWidth(timelineWidth), s.Align(s.Stretch), s.Gap(railMessageGap))

	// railStyle holds the time and the axis. The time keeps its room in
	// every row, so the axis stands where it does in all of them.
	railStyle    = s.Of(s.Width(railWidth), s.NoShrink(true), s.Align(s.Stretch), s.Gap(railTimeGap))
	railTimeBox  = s.Of(s.Width(railWidth-axisWidth-railTimeGap), s.AlignSelf(s.Start))
	railTimeText = s.Of(s.Width(s.Fill), s.Padding(4, 0, 0, 0), rem(11), s.TextColor(textFaint),
		s.FontFeatures("tnum"), s.TextAlign(s.End), s.NoWrap(true))
	railAxisStyle = s.Of(s.Width(axisWidth))
	// railLeadSpine is the line above a node, coming from the message
	// above it; railLeadBlank keeps a node where it stands where no line
	// comes from above; railSpineStyle is the line below a node, going on
	// to the message below it.
	railLeadSpine  = s.Of(s.Width(1), s.Height(railLead), s.Margin(0, 0, 0, spineInset), s.Background(s.Palette.BorderStrong))
	railLeadBlank  = s.Of(s.Width(1), s.Height(railLead), s.Margin(0, 0, 0, spineInset))
	railSpineStyle = s.Of(s.Width(1), s.Grow(1), s.Margin(0, 0, 0, spineInset), s.Background(s.Palette.BorderStrong))
	railNodeStyle  = s.Of(s.Width(nodeSize), s.Height(nodeSize), s.Radius(999),
		s.Margin(0, 0, 0, (axisWidth-nodeSize)/2), s.NoShrink(true))
	railUserNode   = s.Of(s.Background(laneSky))
	railBotlerNode = s.Of(s.BorderWidth(1), s.BorderColor(laneJade), s.Background(s.Transparent))

	// messageColumnStyle holds the turn header and the message, with the
	// room that separates one message from the next in its turn.
	messageColumnStyle = s.Of(s.Grow(1), s.MinWidth(0), s.MaxWidth(contentWidth), s.Gap(6),
		s.Padding(0, 0, messageGap, 0))
	turnHeaderStyle = s.Of(s.Width(s.Fill), s.Height(turnHeaderHeight), s.Direction(s.Horizontal),
		s.Align(s.Center), s.Gap(6))
	turnProjectStyle = s.Of(s.Padding(1, 6), s.Radius(999), s.Background(s.Palette.SurfaceHover),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border))
	// userCardStyle keeps the user's message as a card as wide as its
	// text, at the left of the timeline.
	userCardStyle = s.Of(s.AlignSelf(s.Start), s.MaxWidth(680), s.Padding(10, 14), s.Radius(10),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
	assistantColumnStyle = s.Of(s.Width(s.Fill), s.Gap(5))
	// assistantIdentityStyle is the row naming Botler above every reply:
	// the logo and the name on the left, the copy button at the end.
	assistantIdentityStyle = s.Of(s.Width(s.Fill), s.Height(turnHeaderHeight), s.Direction(s.Horizontal),
		s.Align(s.Center), s.Gap(6))

	dayDividerStyle = s.Of(s.Width(s.Fill), s.MaxWidth(timelineWidth), s.Direction(s.Horizontal),
		s.Align(s.Center), s.Gap(10), s.Padding(14, 0, 12, 0))
	dayDividerLineStyle = s.Of(s.Grow(1), s.Height(1), s.Background(s.Palette.Border))
	dayDividerTextStyle = s.Of(rem(11), s.FontWeight(s.Medium), s.TextColor(s.Palette.TextMuted))
	dayRailTextStyle    = s.Of(rem(11), s.FontWeight(s.Medium), s.TextColor(s.Palette.TextMuted))
	// dayRailStyle keeps its height whether or not it names a day, so
	// that the messages neither change place nor lose the end of the
	// timeline from view as the reader scrolls.
	dayRailStyle = s.Of(s.Width(s.Fill), s.MaxWidth(timelineWidth), s.Height(dayRailHeight), s.NoShrink(true),
		s.Padding(0, 0, 0, railOffset), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border))

	// copyButtonStyle shows the button while the message is hovered or
	// the button has the focus: the message column is a group, so the
	// button follows the pointer over the whole message. It keeps its
	// room, unseen, otherwise.
	copyButtonStyle = s.Of(s.Opacity(0), s.GroupHover(s.Opacity(1)), s.Focused(s.Opacity(1)),
		s.Width(24), s.Height(24), s.Padding(0), s.Radius(6), s.Background(s.Palette.Surface),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Shadow(cardShadow))
	// copyBottomStyle hangs the button under the last message of a turn,
	// in the room that separates it from the next turn.
	copyBottomStyle = s.Of(s.Attach(s.AnchorBottomRight, s.AnchorBottomRight))

	// jumpLatestStyle floats over the corner of the messages, for a
	// reader who scrolled away from the end of the timeline.
	jumpLatestStyle = s.Of(s.Position(s.Absolute), s.Right(20), s.Bottom(12),
		s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.Padding(5, 10), s.Radius(999),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Hover(s.Background(s.Palette.SurfaceHover)))
)

// timelineView is what the timeline showed in its last frame, for the
// strip naming the day in view and the button back to the latest
// message. Its mount tells the view of the list in place from one left
// behind by a list that is gone.
type timelineView struct {
	mount    int
	top      int
	showJump bool
	day      string
}

// timelinePlace is where the reader left the timeline, kept on the app
// so that a list mounted again opens at the same place: at the end of
// the timeline, or with the message that was at the top of the view
// still at the top. known is false until a list has reported a frame, so
// a list the reader has not looked at yet stays where it opens.
type timelinePlace struct {
	known bool
	atEnd bool
	topID string
}

// chatChannel is where a message came from.
type chatChannel struct {
	label string
	icon  *ui.SVG
}

// chatChannelOf names the channel a message came from. An unknown source
// keeps its own name.
func chatChannelOf(source string) chatChannel {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case "telegram":
		return chatChannel{label: "Telegram", icon: vendoredIcon("si-telegram")}
	case "wechat":
		return chatChannel{label: "WeChat", icon: vendoredIcon("si-wechat")}
	case "desktop":
		return chatChannel{label: "Desktop", icon: icons.monitor}
	case "cli":
		return chatChannel{label: "CLI", icon: icons.terminal}
	case "scheduler":
		return chatChannel{label: "Scheduler", icon: icons.calendar}
	case "":
		return chatChannel{}
	default:
		return chatChannel{label: source}
	}
}

// turnKey groups the messages of one turn. The archive names them
// "<turnID>#user" and "<turnID>#assistant"; desktop messages carry their
// task ID. A message with neither is a turn of its own.
func turnKey(message *chatMessage) string {
	if message == nil {
		return ""
	}
	if message.taskID != "" {
		return "task:" + message.taskID
	}
	if base, ok := strings.CutSuffix(message.id, "#user"); ok {
		return "turn:" + base
	}
	if base, ok := strings.CutSuffix(message.id, "#assistant"); ok {
		return "turn:" + base
	}
	return "msg:" + message.id
}

// turnFlags reports whether the message at index starts a turn, ends one,
// or both, by comparing its turn key with its neighbours'.
func turnFlags(messages []*chatMessage, index int) (start, end bool) {
	if index < 0 || index >= len(messages) {
		return false, false
	}
	key := turnKey(messages[index])
	start = index == 0 || turnKey(messages[index-1]) != key
	end = index == len(messages)-1 || turnKey(messages[index+1]) != key
	return start, end
}

// turnStartsAt reports whether the row's message starts a turn. It reads
// the messages and the row's index, so the row is told again as messages
// come or go around it: the message before a new one is no longer the
// last of its turn.
func (a *desktopApp) turnStartsAt(row ui.ListRow) bool {
	start, _ := turnFlags(a.messages.Peek(), row.Index())
	return start
}

// turnEndsAt reports whether the row's message ends a turn.
func (a *desktopApp) turnEndsAt(row ui.ListRow) bool {
	_, end := turnFlags(a.messages.Peek(), row.Index())
	return end
}

// dayStartsAt reports whether the row's message is the first of its day.
func (a *desktopApp) dayStartsAt(row ui.ListRow) bool {
	messages := a.messages.Peek()
	index := row.Index()
	if index < 0 || index >= len(messages) || messages[index].createdAt == 0 {
		return false
	}
	if index == 0 {
		return true
	}
	return !sameDay(messages[index-1].createdAt, messages[index].createdAt)
}

// clockLabel is the time of a message, as the rail's tick.
func clockLabel(ms int64) string {
	if ms == 0 {
		return ""
	}
	return time.UnixMilli(ms).Local().Format("15:04")
}

// dayNumber identifies the local day a timestamp falls on: its date as
// a number, 0 for a message with no time.
func dayNumber(ms int64) int {
	if ms == 0 {
		return 0
	}
	year, month, day := time.UnixMilli(ms).Local().Date()
	return year*10000 + int(month)*100 + day
}

// sameDay reports whether two timestamps fall on the same local day.
func sameDay(a, b int64) bool {
	day := dayNumber(a)
	return day != 0 && day == dayNumber(b)
}

// dayLabel names the day a message falls on: today, yesterday, or the
// date.
func dayLabel(ms int64) string {
	if ms == 0 {
		return ""
	}
	t := time.UnixMilli(ms).Local()
	now := time.Now()
	if t.Year() == now.Year() && t.YearDay() == now.YearDay() {
		return "Today"
	}
	yesterday := now.AddDate(0, 0, -1)
	if t.Year() == yesterday.Year() && t.YearDay() == yesterday.YearDay() {
		return "Yesterday"
	}
	return t.Format("Monday, Jan 2")
}

// dayDividerLabel names the day a divider stands for, with the count of
// the messages of that day among the loaded ones.
func dayDividerLabel(ms int64, messages []*chatMessage) string {
	label := dayLabel(ms)
	if label == "" {
		return ""
	}
	day := dayNumber(ms)
	count := 0
	for _, message := range messages {
		if dayNumber(message.createdAt) == day {
			count++
		}
	}
	if count <= 1 {
		return label
	}
	return label + " · " + strconv.Itoa(count) + " messages"
}

// messageLabel names a message for assistive technology: when it was
// said, where it came from, who said it and what it says.
func messageLabel(message *chatMessage) string {
	who := "Botler"
	if message.role == "user" {
		who = "You"
	}
	head := who
	if channel := chatChannelOf(message.source); channel.label != "" {
		head = channel.label + ", " + who
	}
	if clock := clockLabel(message.createdAt); clock != "" {
		head = clock + " " + head
	}
	text := strings.TrimSpace(message.text.Peek())
	if text == "" {
		return head
	}
	return head + ": " + truncateText(text, 60)
}

// railPart names a part of the rail for the tests' lookups. The rail is
// decoration: assistive technology has the row's name, and this keeps
// the part out of what it reads.
func railPart(el ui.Element, name string) ui.Element {
	return el.Label(name).AccessHidden(true)
}

// projectLane picks the chip colors of a project. The lane comes from the
// project's name, so the same project wears the same color across
// sessions and machines without anything stored for it.
func projectLane(project string) lanePalette {
	name := strings.ToLower(strings.TrimSpace(project))
	hash := uint32(2166136261)
	for i := 0; i < len(name); i++ {
		hash ^= uint32(name[i])
		hash *= 16777619
	}
	return lanePalettes[hash%uint32(len(lanePalettes))]
}

// turnHeaderView names the turn: the channel it came from and the
// project it belongs to. The time is on the rail, so it is not repeated.
// The user message that opens a turn carries the button that copies it
// here, at the end of the line, where nothing is written.
func (a *desktopApp) turnHeaderView(message *chatMessage) {
	channel := chatChannelOf(message.source)
	ui.Row().Style(turnHeaderStyle).Children(func() {
		ui.Show(a.customIdentityActive, func() {
			a.userIdentityHeaderView(message, channel)
		}, func() {
			a.channelTurnHeaderView(message, channel)
		})
	})
}

// channelTurnHeaderView names the default turn header: the channel glyph
// and label, the project chip and the copy button.
func (a *desktopApp) channelTurnHeaderView(message *chatMessage, channel chatChannel) {
	if channel.icon != nil {
		iconGlyph(channel.icon, 14)
	}
	if channel.label != "" {
		ui.Text(channel.label).Style(rem(12), s.FontWeight(s.Medium), s.TextColor(s.Palette.TextMuted))
	}
	a.turnHeaderTail(message)
}

// userIdentityHeaderView draws the turn header once the user has set a
// display name or an avatar: the avatar and name replace the channel
// glyph, and a non-desktop channel stays named after it as a suffix, so
// Telegram and WeChat messages still say where they came from.
func (a *desktopApp) userIdentityHeaderView(message *chatMessage, channel chatChannel) {
	a.userAvatarView(18)
	ui.Text(func() string {
		if name := desktopclient.NormalizeDisplayName(a.sfDisplayName.Get()); name != "" {
			return name
		}
		if channel.label != "" {
			return channel.label
		}
		return "You"
	}).Style(rem(12), s.FontWeight(s.Medium), s.TextColor(s.Palette.TextMuted))
	ui.Show(func() bool {
		return desktopclient.NormalizeDisplayName(a.sfDisplayName.Get()) != "" &&
			channel.label != "" && !isDesktopSource(message.source)
	}, func() {
		ui.Text("·").Style(smallFaintStyle)
		if channel.icon != nil {
			iconGlyph(channel.icon, 12)
		}
		ui.Text(channel.label).Style(smallFaintStyle)
	})
	a.turnHeaderTail(message)
}

// turnHeaderTail closes a turn header with the project chip and the copy
// button of the message that opens the turn.
func (a *desktopApp) turnHeaderTail(message *chatMessage) {
	if message.project != "" {
		lane := projectLane(message.project)
		ui.Box().Style(turnProjectStyle, s.Background(lane.face), s.BorderColor(lane.border)).Children(func() {
			ui.Text(message.project).Style(rem(11), s.TextColor(lane.text), s.SingleLine(true))
		})
	}
	ui.Spacer()
	a.copyButton(message)
}

// isDesktopSource reports whether a message came from this desktop app.
func isDesktopSource(source string) bool {
	return strings.EqualFold(strings.TrimSpace(source), "desktop")
}

// assistantIdentityView names Botler above every reply, as the turn
// header names the user's channel: the logo and the name on the left and
// the copy button at the end. A reply that opens a turn of its own has no
// turn header before it, so it also names the channel and carries the
// project chip the header would have shown; under a user's message those
// are already told once and are not repeated.
func (a *desktopApp) assistantIdentityView(message *chatMessage, row ui.ListRow) {
	ui.Row().Style(assistantIdentityStyle).Children(func() {
		brandMark(brandBitmap(18), 18, 5).Label("Botler avatar").AccessHidden(true)
		ui.Text("Botler").Style(rem(12), s.FontWeight(s.Medium), s.TextColor(s.Palette.TextMuted))
		ui.Show(func() bool { return a.turnStartsAt(row) }, func() {
			if channel := chatChannelOf(message.source); channel.label != "" {
				ui.Text("·").Style(smallFaintStyle)
				ui.Text(channel.label).Style(smallFaintStyle)
			}
			if message.project != "" {
				lane := projectLane(message.project)
				ui.Box().Style(turnProjectStyle, s.Background(lane.face), s.BorderColor(lane.border)).Children(func() {
					ui.Text(message.project).Style(rem(11), s.TextColor(lane.text), s.SingleLine(true))
				})
			}
		})
		ui.Spacer()
		ui.Show(func() bool { return messageDurationMs(message) > 0 }, func() {
			ui.Text(func() string { return durationLabel(messageDurationMs(message)) }).
				Style(rem(11), s.TextColor(textFaint), s.FontFeatures("tnum"), s.NoWrap(true)).
				Label(func() string {
					if label := durationLabel(messageDurationMs(message)); label != "" {
						return "Task duration " + label
					}
					return "Task duration"
				})
		})
		a.copyButton(message)
	})
}

// dayDividerView separates the day the message below it falls on. It
// keeps its own place, so that the strip naming the day in view knows
// whether the divider itself still shows it.
func (a *desktopApp) dayDividerView(message *chatMessage) {
	row := ui.Row().Style(dayDividerStyle).Children(func() {
		ui.Box().Style(dayDividerLineStyle)
		ui.Text(func() string {
			return dayDividerLabel(message.createdAt, a.messages.Peek())
		}).Style(dayDividerTextStyle)
		ui.Box().Style(dayDividerLineStyle)
	})
	a.dayDividers[message.id] = row
}

// chatRailView draws the time, the node and the spine of a message.
func (a *desktopApp) chatRailView(message *chatMessage, row ui.ListRow) {
	ui.Row().Style(railStyle).Children(func() {
		ui.Box().Style(railTimeBox).Children(func() {
			ui.Show(func() bool { return a.turnStartsAt(row) && message.createdAt > 0 }, func() {
				ui.Text(clockLabel(message.createdAt)).Style(railTimeText)
			})
		})
		ui.Column().Style(railAxisStyle).Children(func() {
			// The line from above comes from the message above it in the
			// same turn, across no day divider.
			ui.Show(func() bool { return !a.turnStartsAt(row) && !a.dayStartsAt(row) }, func() {
				railPart(ui.Box().Style(railLeadSpine), "timeline spine above "+message.id)
			}, func() {
				ui.Box().Style(railLeadBlank)
			})
			node := ui.Box().Style(railNodeStyle)
			if message.role == "user" {
				node.Style(railUserNode)
			} else {
				node.Style(railBotlerNode)
			}
			railPart(node, "timeline node "+message.id)
			ui.Show(func() bool { return !a.turnEndsAt(row) }, func() {
				railPart(ui.Box().Style(railSpineStyle), "timeline spine below "+message.id)
			})
		})
	})
}

// messageRow draws one message of the timeline: the day it falls on, its
// rail, the turn it belongs to and the message itself.
func (a *desktopApp) messageRow(message *chatMessage, row ui.ListRow) {
	ui.Column().Style(timelineColumnStyle).Children(func() {
		ui.Show(func() bool { return a.dayStartsAt(row) }, func() {
			a.dayDividerView(message)
		})
		ui.Row().Style(timelineRowStyle).Children(func() {
			a.chatRailView(message, row)
			ui.Column().Style(messageColumnStyle, s.When(func() bool {
				return !a.turnStartsAt(row)
			}, s.Padding(0, 0, turnGap, 0))).Group().Children(func() {
				if message.role == "user" {
					ui.Show(func() bool { return a.turnStartsAt(row) }, func() {
						a.turnHeaderView(message)
					})
					a.userMessageView(message)
					a.copyMessageView(message, row)
					return
				}
				a.assistantMessageView(message, row)
			})
		})
	})
}

// copyMessageView hangs the button of a message under its content. A user
// message that opens a turn carries its button in the turn header and a
// reply carries it in its identity row; any other message carries it here,
// in the room under the content, so no button ever lies over the text.
func (a *desktopApp) copyMessageView(message *chatMessage, row ui.ListRow) {
	ui.Show(func() bool { return !a.turnStartsAt(row) }, func() {
		a.copyButton(message, copyBottomStyle)
	})
}

// copyButton makes the button that copies a message. A reply's button
// shows once the reply is done and its Markdown has finished fading in,
// so that it neither lands in the middle of the words nor moves them as
// they come. It is no stop of Tab: a long timeline would otherwise have
// a stop for every message between the reader and the composer. The
// pointer and assistive technology reach it all the same.
func (a *desktopApp) copyButton(message *chatMessage, place ...s.Attr) {
	ui.Show(func() bool { return copyVisible(message) }, func() {
		btn := ui.Button("").Label(func() string { return copyButtonLabel(message) }).Tooltip("Copy message").TabStop(false).
			OnClick(func() { a.copyMessage(message) }).Style(append([]s.Attr{copyButtonStyle}, place...)...)
		btn.Children(func() {
			ui.Show(func() bool { return a.copiedMessageID.Get() == message.id }, func() {
				iconGlyph(icons.check, 14)
			}, func() {
				iconGlyph(icons.copy, 14)
			})
		})
	})
}

// copyVisible reports whether the button copying a message shows. A
// user's message is there at once; a reply's waits for its text to be
// all there and fully revealed. A message made without a reveal signal,
// as the tests make them, shows its button at once.
func copyVisible(message *chatMessage) bool {
	if message == nil || message.role == "user" || message.revealed == nil || message.done == nil {
		return true
	}
	return message.done.Get() && message.revealed.Get()
}

// copyButtonLabel names the button that copies a message, after the
// message it copies: several buttons in a long timeline would otherwise
// share one name.
func copyButtonLabel(message *chatMessage) string {
	if message.text == nil {
		return "Copy message"
	}
	text := strings.TrimSpace(message.text.Get())
	if text == "" {
		return "Copy message"
	}
	return "Copy message: " + truncateText(text, 40)
}

// copyMessage puts the message on the clipboard and says so for a
// moment.
func (a *desktopApp) copyMessage(message *chatMessage) {
	text := message.text.Peek()
	if strings.TrimSpace(text) == "" {
		return
	}
	c := ui.Current()
	c.WriteClipboardThen(text, func(err error) {
		if err != nil {
			return
		}
		a.copiedMessageID.Set(message.id)
		c.After(1500*time.Millisecond, func() {
			if a.copiedMessageID.Peek() == message.id {
				a.copiedMessageID.Set("")
			}
		})
	})
}

// dayRailView names the day the messages in view belong to, for a reader
// who scrolled up into it. It names nothing while the divider of that
// day shows it.
func (a *desktopApp) dayRailView(mount int) {
	ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(0, 18)).Children(func() {
		ui.Row().Style(dayRailStyle, s.When(func() bool {
			view := a.timelineView.Get()
			return view.mount == mount && view.day != ""
		}, s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border))).Children(func() {
			ui.Text(func() string {
				view := a.timelineView.Get()
				if view.mount != mount {
					return ""
				}
				return view.day
			}).Style(dayRailTextStyle)
		})
	})
}

// dayInView names the day the topmost message in view falls on, with the
// count of that day's messages among the loaded ones. It is empty while
// the divider of that day shows it, which it does while the divider is
// in the list's view.
func (a *desktopApp) dayInView(top int) string {
	messages := a.messages.Peek()
	if top < 0 || top >= len(messages) {
		return ""
	}
	message := messages[top]
	if divider, ok := a.dayDividers[message.id]; ok && divider.Valid() {
		list := a.chatList.Bounds()
		box := divider.Bounds()
		if box.Y >= list.Y-1 && box.Y < list.Y+list.H {
			// The divider shows the day itself.
			return ""
		}
	}
	return dayDividerLabel(message.createdAt, messages)
}

// scrollTimelineBy scrolls the timeline by a wheel's move over what
// floats above it, as the wheel does over the messages themselves.
func (a *desktopApp) scrollTimelineBy(ev ui.ScrollEvent) bool {
	if a.chatList == nil || !a.chatList.Valid() {
		return false
	}
	return a.chatList.ScrollBy(ev.DY)
}

// jumpLatestView floats a button over the messages that goes back to the
// end of the timeline, for a reader who scrolled away from it.
func (a *desktopApp) jumpLatestView(mount int) {
	ui.Show(func() bool {
		view := a.timelineView.Get()
		return view.mount == mount && view.showJump
	}, func() {
		btn := ui.Button("").Label("Jump to latest").Tooltip("Jump to latest").
			OnScroll(a.scrollTimelineBy).
			OnClick(a.jumpToLatest).Style(jumpLatestStyle)
		btn.Children(func() {
			iconGlyph(icons.arrowDown, 14)
			ui.Text("Jump to latest").Style(s.NoWrap(true))
		})
	})
}

// jumpToLatest goes back to the end of the timeline. The button goes at
// once: the list reports that it shows its end a frame later, and the
// button would stay that long where the reader had pressed it.
func (a *desktopApp) jumpToLatest() {
	if a.chatList == nil || !a.chatList.Valid() {
		return
	}
	a.timelineReachedEnd = false
	a.timelinePlace = timelinePlace{known: true, atEnd: true}
	view := a.timelineView.Peek()
	view.showJump = false
	a.timelineView.Set(view)
	a.chatList.ScrollToEnd()
}

// resetTimelineContext forgets where the reader was in the timeline, as
// its messages are replaced: the reader has not been at the end of the
// new ones yet, and the view does not arrive at their top from below.
func (a *desktopApp) resetTimelineContext() {
	a.timelineReachedEnd = false
	a.timelineTopRow = 0
	a.timelinePlace = timelinePlace{}
	a.timelineView.Set(timelineView{})
	// The dividers of the messages that are gone go with them.
	clear(a.dayDividers)
}

// restoreTimelinePlace puts the list mounted again where the reader left
// it. It reports whether it gave the list a place to land on: the list
// lands there in the next frame, so the context waits for that frame
// rather than telling the view where the list opens.
func (a *desktopApp) restoreTimelinePlace(mount int, place timelinePlace) bool {
	if mount != a.timelineMount || a.chatList == nil || !a.chatList.Valid() {
		return false
	}
	if a.scrollLatestOnce || place.known && place.atEnd {
		a.scrollLatestOnce = false
		a.scrollToLatest()
		return true
	}
	if !place.known {
		return false
	}
	messages := a.messages.Peek()
	for i, message := range messages {
		if message.id == place.topID {
			a.chatList.ScrollTo(i, s.Start)
			return true
		}
	}
	// The message the reader stopped at is gone: show the latest one.
	a.scrollToLatest()
	return true
}

// arrivedAtTop reports whether the reader has just come to the top of
// the loaded messages from below, which is when older messages are
// loaded: once for each arrival, so that a page bringing nothing new is
// not asked for again until the reader scrolls away and back.
func arrivedAtTop(previousTop, top int) bool {
	return top == 0 && previousTop > 0
}

// updateTimelineContext keeps the day rail, the jump-to-latest button
// and the loading of older messages in step with what the list shows. It
// runs after each frame, as the list scrolls.
func (a *desktopApp) updateTimelineContext(mount int) {
	list := a.chatList
	if list == nil || !list.Valid() {
		return
	}
	messages := a.messages.Peek()
	first, last := list.Visible()
	if first < 0 || first >= len(messages) {
		return
	}
	// At the end of the timeline the reader has all the messages at
	// hand: only from there does scrolling up show the button back to
	// the latest message, as a list opening at its top is about to be
	// scrolled there. The list's own report of its end lags a frame, so
	// all of it in view counts as the end at once.
	atEnd := list.AtEnd() || first == 0 && last >= len(messages)
	if atEnd {
		a.timelineReachedEnd = true
	}
	place := timelinePlace{known: true, atEnd: atEnd}
	if !atEnd && first < len(messages) {
		place.topID = messages[first].id
	}
	a.timelinePlace = place
	view := timelineView{
		mount:    mount,
		top:      first,
		showJump: a.timelineReachedEnd && !atEnd,
		day:      a.dayInView(first),
	}
	if a.timelineView.Peek() != view {
		a.timelineView.Set(view)
	}
	arrived := arrivedAtTop(a.timelineTopRow, first)
	a.timelineTopRow = first
	if !arrived || !a.timelineHasMore.Peek() || a.timelineLoading.Peek() {
		return
	}
	a.loadOlderTimeline()
}
