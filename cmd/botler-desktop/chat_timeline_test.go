package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// timelineSeed is one message of a seeded timeline.
type timelineSeed struct {
	id        string
	offset    time.Duration
	role      string
	source    string
	project   string
	taskID    string
	text      string
	dayOffset int
}

// seededTimelineApp makes an app showing the given messages, the first of
// them `days` days before today.
func seededTimelineApp(t *testing.T, days int, seeds []timelineSeed) *desktopApp {
	t.Helper()
	t.Setenv("BOTLER_DESKTOP_CONFIG_DIR", t.TempDir())
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	now := time.Now()
	base := time.Date(now.Year(), now.Month(), now.Day(), 9, 0, 0, 0, now.Location()).AddDate(0, 0, -days)
	messages := make([]*chatMessage, 0, len(seeds))
	for _, seed := range seeds {
		at := base.AddDate(0, 0, seed.dayOffset).Add(seed.offset)
		messages = append(messages, &chatMessage{
			id:        seed.id,
			createdAt: at.UnixMilli(),
			role:      seed.role,
			source:    seed.source,
			project:   seed.project,
			taskID:    seed.taskID,
			text:      ui.NewSignal(seed.text),
			done:      ui.NewSignal(true),
			status:    ui.NewSignal(""),
		})
	}
	app.messages.Set(messages)
	return app
}

// twoTurns are two turns of one day: a Telegram turn and a desktop turn.
func twoTurns() []timelineSeed {
	return []timelineSeed{
		{id: "a-user", role: "user", source: "telegram", project: "notes", taskID: "A", text: "Question one"},
		{id: "a-bot", offset: time.Second, role: "assistant", source: "telegram", project: "notes", taskID: "A", text: "Answer one"},
		{id: "b-user", offset: 30 * time.Minute, role: "user", source: "desktop", taskID: "B", text: "Question two"},
		{id: "b-bot", offset: 30*time.Minute + time.Second, role: "assistant", source: "desktop", taskID: "B", text: "Answer two"},
	}
}

// extraTurns are more desktop turns, after the ones of twoTurns, so
// that a timeline is tall enough to scroll.
func extraTurns(n, dayOffset int) []timelineSeed {
	seeds := make([]timelineSeed, 0, n*2)
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("x-%02d", i)
		offset := 3*time.Hour + time.Duration(i)*2*time.Minute
		seeds = append(seeds,
			timelineSeed{id: id + "-user", offset: offset, role: "user", source: "desktop", taskID: id, text: fmt.Sprintf("Extra question %d", i), dayOffset: dayOffset},
			timelineSeed{id: id + "-bot", offset: offset + time.Second, role: "assistant", source: "desktop", taskID: id, text: fmt.Sprintf("Extra answer %d", i), dayOffset: dayOffset},
		)
	}
	return seeds
}

func countTexts(texts []string, want string) int {
	n := 0
	for _, text := range texts {
		if text == want {
			n++
		}
	}
	return n
}

func mustFind(t *testing.T, tester *ui.Tester, name string) ui.Rect {
	t.Helper()
	rect, ok := tester.Find(name)
	if !ok {
		t.Fatalf("%q not found; texts=%v", name, tester.Texts())
	}
	return rect
}

func mustNotFind(t *testing.T, tester *ui.Tester, name string) {
	t.Helper()
	if _, ok := tester.Find(name); ok {
		t.Fatalf("%q should not be there", name)
	}
}

func TestTurnKeyGroupsTheMessagesOfOneTask(t *testing.T) {
	byTask := &chatMessage{id: "local:task-1:user", taskID: "task-1"}
	byArchive := &chatMessage{id: "turn-7#user"}
	byArchiveReply := &chatMessage{id: "turn-7#assistant"}
	alone := &chatMessage{id: "old-record"}
	cases := []struct {
		name    string
		message *chatMessage
		want    string
	}{
		{"task id", byTask, "task:task-1"},
		{"archive user", byArchive, "turn:turn-7"},
		{"archive assistant", byArchiveReply, "turn:turn-7"},
		{"neither", alone, "msg:old-record"},
		{"nil", nil, ""},
	}
	for _, tc := range cases {
		if got := turnKey(tc.message); got != tc.want {
			t.Errorf("%s: turnKey = %q, want %q", tc.name, got, tc.want)
		}
	}

	messages := []*chatMessage{byTask, {id: "local:task-1:assistant", taskID: "task-1"}, alone}
	if start, end := turnFlags(messages, 0); !start || end {
		t.Errorf("first of a turn: start=%v end=%v, want true false", start, end)
	}
	if start, end := turnFlags(messages, 1); start || !end {
		t.Errorf("last of a turn: start=%v end=%v, want false true", start, end)
	}
	if start, end := turnFlags(messages, 2); !start || !end {
		t.Errorf("a turn of one: start=%v end=%v, want true true", start, end)
	}
	if start, end := turnFlags(messages, 3); start || end {
		t.Errorf("past the end: start=%v end=%v, want false false", start, end)
	}
	if start, end := turnFlags(messages, -1); start || end {
		t.Errorf("before the start: start=%v end=%v, want false false", start, end)
	}
}

func TestSameDayComparesLocalCalendarDays(t *testing.T) {
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 23, 59, 0, 0, now.Location())
	yesterday := today.AddDate(0, 0, -1)
	if !sameDay(today.UnixMilli(), today.Add(-time.Hour).UnixMilli()) {
		t.Error("two times on the same day are not the same day")
	}
	if sameDay(today.UnixMilli(), yesterday.UnixMilli()) {
		t.Error("today and yesterday are the same day")
	}
	if sameDay(0, today.UnixMilli()) || sameDay(today.UnixMilli(), 0) {
		t.Error("a message without a time is the same day as one with")
	}
}

func TestTimelineRailJoinsTheMessagesOfATurn(t *testing.T) {
	app := seededTimelineApp(t, 0, twoTurns())
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	tester.Frame()

	// One axis: every node stands at the same place, in the order of the
	// messages.
	var nodes []ui.Rect
	for _, id := range []string{"a-user", "a-bot", "b-user", "b-bot"} {
		nodes = append(nodes, mustFind(t, tester, "timeline node "+id))
	}
	for i, node := range nodes {
		if diff := node.X - nodes[0].X; diff < -0.5 || diff > 0.5 {
			t.Errorf("node %d stands at x=%.1f, the first at %.1f", i, node.X, nodes[0].X)
		}
		if i > 0 && node.Y <= nodes[i-1].Y {
			t.Errorf("node %d at y=%.1f is not below node %d at y=%.1f", i, node.Y, i-1, nodes[i-1].Y)
		}
	}

	// The spine joins the messages of a turn and stops at its ends.
	below := mustFind(t, tester, "timeline spine below a-user")
	above := mustFind(t, tester, "timeline spine above a-bot")
	if gap := above.Y - (below.Y + below.H); gap < -1.5 || gap > 1.5 {
		t.Errorf("the spine leaves a gap of %.1f DIPs between the messages of a turn", gap)
	}
	if gap := nodes[1].Y - (above.Y + above.H); gap < -1.5 || gap > 1.5 {
		t.Errorf("the spine stops %.1f DIPs short of the next node", gap)
	}
	mustNotFind(t, tester, "timeline spine below a-bot")
	mustNotFind(t, tester, "timeline spine above b-user")
	mustFind(t, tester, "timeline spine below b-user")
	mustFind(t, tester, "timeline spine above b-bot")

	// The time is on the rail once a turn, and the channel is named once
	// a turn.
	texts := tester.Texts()
	if got := countTexts(texts, "09:00"); got != 1 {
		t.Errorf("the time of a turn shows %d times, want 1: %v", got, texts)
	}
	if got := countTexts(texts, "09:30"); got != 1 {
		t.Errorf("the time of a turn shows %d times, want 1: %v", got, texts)
	}
	if got := countTexts(texts, "Telegram"); got != 1 {
		t.Errorf("the channel of a turn shows %d times, want 1: %v", got, texts)
	}
	if got := countTexts(texts, "Desktop"); got != 1 {
		t.Errorf("the channel of a turn shows %d times, want 1: %v", got, texts)
	}
}

func TestTimelineKeepsEveryMessageOnTheLeft(t *testing.T) {
	seeds := twoTurns()
	app := seededTimelineApp(t, 0, seeds)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	tester.Frame()

	list, ok := tester.AccessByRole(ui.RoleList, "Conversation")
	if !ok {
		t.Fatal("conversation list not found")
	}
	center := list.Bounds.X + list.Bounds.W/2
	for _, seed := range seeds {
		rect := mustFind(t, tester, seed.text)
		if rect.X >= center {
			t.Errorf("%s is at x=%.1f, right of the middle of the list at %.1f", seed.id, rect.X, center)
		}
	}
	// The user's card and the reply start at the same place.
	if diff := mustFind(t, tester, "Question one").X - mustFind(t, tester, "Answer one").X; diff < -1 || diff > 1 {
		t.Errorf("the user's message starts %.1f DIPs from the reply's, want the same place", diff)
	}
}

func TestTimelineDividesTheDaysOnce(t *testing.T) {
	seeds := twoTurns()
	for i := range seeds {
		if i >= 2 {
			seeds[i].dayOffset = 1
		}
	}
	app := seededTimelineApp(t, 1, seeds)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	tester.Frame()

	texts := tester.Texts()
	for _, want := range []string{"Yesterday · 2 messages", "Today · 2 messages"} {
		if got := countTexts(texts, want); got != 1 {
			t.Errorf("%q shows %d times, want 1: %v", want, got, texts)
		}
	}
	if got := countTexts(texts, "Today"); got != 0 {
		t.Errorf("a day with two messages is labelled without its count: %v", texts)
	}
}

func TestTimelineNamesTheDayInViewOnlyWhenItsDividerIsOut(t *testing.T) {
	seeds := twoTurns()
	seeds[2].dayOffset = 1
	seeds[3].dayOffset = 1
	seeds = append(seeds, extraTurns(5, 1)...)
	app := seededTimelineApp(t, 1, seeds)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	tester.Frame()

	// At the top of the timeline the first message is in view, and its
	// divider says the day.
	if got := app.timelineView.Peek().day; got != "" {
		t.Errorf("the strip names %q while the divider of the day shows it", got)
	}

	// With the top of the view on the first message of today, its divider
	// is at the top of the view.
	app.chatList.ScrollTo(2, s.Start)
	tester.Frame()
	tester.Frame()
	if got := app.timelineView.Peek().day; got != "" {
		t.Errorf("the strip names %q while the divider of the day shows it", got)
	}

	// One message further the divider is gone, and the strip says the day.
	app.chatList.ScrollTo(3, s.Start)
	tester.Frame()
	tester.Frame()
	if got := app.timelineView.Peek().day; got != "Today · 12 messages" {
		t.Errorf("the strip names %q, want %q", got, "Today · 12 messages")
	}
	if !tester.HasText("Today · 12 messages") {
		t.Errorf("the strip does not show the day: %v", tester.Texts())
	}
}

func TestTimelineJumpToLatestWaitsForTheReaderToLeaveTheEnd(t *testing.T) {
	app := seededTimelineApp(t, 0, append(twoTurns(), extraTurns(8, 0)...))
	app.scrollLatestOnce = true
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	tester.Frame()
	if tester.HasText("Jump to latest") {
		t.Fatal("the button back to the latest message shows at the end of the timeline")
	}

	app.chatList.ScrollTo(0, s.Start)
	tester.Frame()
	tester.Frame()
	button := mustFind(t, tester, "Jump to latest")
	list, ok := tester.AccessByRole(ui.RoleList, "Conversation")
	if !ok {
		t.Fatal("conversation list not found")
	}
	if button.Y < list.Bounds.Y || button.Y+button.H > list.Bounds.Y+list.Bounds.H {
		t.Errorf("the button lies outside the list: button=%+v list=%+v", button, list.Bounds)
	}

	if err := tester.Click("Jump to latest"); err != nil {
		t.Fatalf("clicking the button: %v", err)
	}
	tester.Frame()
	tester.Frame()
	if _, last := app.chatList.Visible(); last < len(app.messages.Peek()) {
		t.Errorf("the button left the list at row %d of %d", last, len(app.messages.Peek()))
	}
	if tester.HasText("Jump to latest") {
		t.Error("the button stays after going back to the latest message")
	}
}

func TestTimelineKeepsTheEndAcrossPages(t *testing.T) {
	app := seededTimelineApp(t, 0, append(twoTurns(), extraTurns(8, 0)...))
	app.scrollLatestOnce = true
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	tester.Frame()
	tester.Frame()

	app.nav.Set("search")
	tester.Frame()
	tester.Frame()
	app.nav.Set("chat")
	tester.Frame()
	tester.Frame()
	tester.Frame()
	if app.chatList == nil || !app.chatList.Valid() {
		t.Fatal("chat list was not mounted again")
	}
	if _, last := app.chatList.Visible(); last < len(app.messages.Peek()) {
		t.Errorf("the timeline returned to row %d of %d, want the end", last, len(app.messages.Peek()))
	}
	if tester.HasText("Jump to latest") {
		t.Error("the button back to the latest message shows after returning to the chat")
	}
}

func TestTimelineKeepsTheReadersPlaceAcrossPages(t *testing.T) {
	app := seededTimelineApp(t, 0, append(twoTurns(), extraTurns(8, 0)...))
	app.scrollLatestOnce = true
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	tester.Frame()
	tester.Frame()

	app.chatList.ScrollTo(4, s.Start)
	tester.Frame()
	tester.Frame()
	if first, _ := app.chatList.Visible(); first != 4 {
		t.Fatalf("visible first row = %d, want 4", first)
	}

	app.nav.Set("search")
	tester.Frame()
	tester.Frame()
	app.nav.Set("chat")
	tester.Frame()
	tester.Frame()
	tester.Frame()
	if app.chatList == nil || !app.chatList.Valid() {
		t.Fatal("chat list was not mounted again")
	}
	if first, _ := app.chatList.Visible(); first != 4 {
		t.Errorf("the timeline returned to row %d, want row 4", first)
	}
	if !tester.HasText("Jump to latest") {
		t.Error("the button back to the latest message does not show away from the end")
	}
}

func TestTimelineLoadsOlderMessagesOnceOnReachingTheTop(t *testing.T) {
	hits := make(chan string, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits <- r.URL.Query().Get("before")
		_ = json.NewEncoder(w).Encode(desktopclient.TimelineResponse{
			Items: []desktopclient.TimelineItem{
				{ID: "older-user", Role: "user", Source: "telegram", TaskID: "old", Text: "Older question", CreatedAt: 1},
				{ID: "older-bot", Role: "assistant", Source: "telegram", TaskID: "old", Text: "Older answer", CreatedAt: 2},
			},
			NextCursor: "cursor-2",
			HasMore:    true,
		})
	}))
	defer server.Close()

	seeds := append(twoTurns(), extraTurns(8, 0)...)
	app := seededTimelineApp(t, 0, seeds)
	app.client = desktopclient.NewClient(server.URL, "", server.Client())
	app.conn.Set("External backend")
	app.timelineHasMore.Set(true)
	app.timelineCursor.Set("cursor-1")
	app.scrollLatestOnce = true
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	tester.Frame()

	// At the end of the timeline nothing is asked for.
	select {
	case before := <-hits:
		t.Fatalf("older messages were asked for at the end of the timeline (before=%q)", before)
	default:
	}

	app.chatList.ScrollTo(0, s.Start)
	tester.Frame()
	select {
	case before := <-hits:
		if before != "cursor-1" {
			t.Errorf("older messages were asked for before %q, want cursor-1", before)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reaching the top did not ask for older messages")
	}

	// The answer comes back to the view, which keeps its place.
	deadline := time.Now().Add(5 * time.Second)
	for app.timelineLoading.Peek() && time.Now().Before(deadline) {
		tester.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	tester.Frame()
	tester.Frame()
	if app.timelineLoading.Peek() {
		t.Fatal("the timeline is still loading older messages")
	}
	if got := len(app.messages.Peek()); got != len(seeds)+2 {
		t.Fatalf("messages = %d, want %d", got, len(seeds)+2)
	}
	if first, _ := app.chatList.Visible(); first != 2 {
		t.Errorf("the view moved to row %d, want the message it showed at row 2", first)
	}
	select {
	case before := <-hits:
		t.Fatalf("a second page was asked for without the reader scrolling (before=%q)", before)
	default:
	}
	if !tester.HasText("Older question") {
		t.Errorf("the older messages do not show: %v", tester.Texts())
	}
}

func TestTimelineCopiesTheMessageOfEveryButton(t *testing.T) {
	app := seededTimelineApp(t, 0, twoTurns())
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	tester.Frame()

	buttons := 0
	for _, info := range tester.AccessAll() {
		if info.Role == ui.RoleButton && strings.HasPrefix(info.Name, "Copy message: ") {
			buttons++
		}
	}
	if buttons != 4 {
		t.Fatalf("copy buttons = %d, want one for each of the 4 messages", buttons)
	}

	// The first message of a turn: its button is in the turn header.
	if err := tester.Click("Copy message: Question one"); err != nil {
		t.Fatalf("clicking the copy button: %v", err)
	}
	tester.Frame()
	if got := tester.Clipboard(); got != "Question one" {
		t.Errorf("clipboard = %q, want %q", got, "Question one")
	}
	if got := app.copiedMessageID.Peek(); got != "a-user" {
		t.Errorf("the copied message is %q, want a-user", got)
	}

	// The reply: its button hangs under it.
	if err := tester.Click("Copy message: Answer one"); err != nil {
		t.Fatalf("clicking the copy button under the reply: %v", err)
	}
	tester.Frame()
	if got := tester.Clipboard(); got != "Answer one" {
		t.Errorf("clipboard = %q, want %q", got, "Answer one")
	}
	if got := app.copiedMessageID.Peek(); got != "a-bot" {
		t.Errorf("the copied message is %q, want a-bot", got)
	}
}

func TestTimelineNamesEveryMessageForAssistiveTechnology(t *testing.T) {
	app := seededTimelineApp(t, 0, twoTurns())
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	tester.Frame()

	for _, want := range []string{
		"09:00 Telegram, You: Question one",
		"09:00 Telegram, Botler: Answer one",
		"09:30 Desktop, You: Question two",
		"09:30 Desktop, Botler: Answer two",
	} {
		if _, ok := tester.AccessByRole(ui.RoleListItem, want); !ok {
			t.Errorf("no message named %q", want)
		}
	}
	for _, info := range tester.AccessAll() {
		if strings.HasPrefix(info.Name, "timeline ") {
			t.Errorf("the rail is read as %q", info.Name)
		}
	}
}

func TestTimelineDayDividerLabelCountsTheMessagesOfTheDay(t *testing.T) {
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 9, 0, 0, 0, now.Location())
	messages := []*chatMessage{
		{createdAt: today.UnixMilli()},
		{createdAt: today.Add(time.Minute).UnixMilli()},
		{createdAt: today.AddDate(0, 0, -1).UnixMilli()},
	}
	if got := dayDividerLabel(today.UnixMilli(), messages); got != "Today · 2 messages" {
		t.Errorf("dayDividerLabel = %q, want %q", got, "Today · 2 messages")
	}
	if got := dayDividerLabel(today.AddDate(0, 0, -1).UnixMilli(), messages); got != "Yesterday" {
		t.Errorf("dayDividerLabel = %q, want %q", got, "Yesterday")
	}
	if got := dayDividerLabel(0, messages); got != "" {
		t.Errorf("dayDividerLabel of a message without a time = %q, want empty", got)
	}
}

func TestDayLabelNamesPastDaysWithWeekdayAndDate(t *testing.T) {
	now := time.Now()
	at := time.Date(now.Year()-1, time.March, 15, 9, 0, 0, 0, now.Location())
	weekdays := []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
	want := weekdays[at.Weekday()] + ", Mar 15"
	if got := dayLabel(at.UnixMilli()); got != want {
		t.Errorf("dayLabel of a past day = %q, want %q", got, want)
	}
}

func TestTimelineGivesEveryMessageItsCopyButton(t *testing.T) {
	app := seededTimelineApp(t, 0, []timelineSeed{
		{id: "c-user", role: "user", source: "desktop", taskID: "C", text: "First of the turn"},
		{id: "c-middle", offset: time.Second, role: "assistant", source: "desktop", taskID: "C", text: "Middle of the turn"},
		{id: "c-bot", offset: 2 * time.Second, role: "assistant", source: "desktop", taskID: "C", text: "Last of the turn"},
	})
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	tester.Frame()

	names := map[string]bool{}
	for _, info := range tester.AccessAll() {
		if info.Role == ui.RoleButton && strings.HasPrefix(info.Name, "Copy message: ") {
			names[info.Name] = true
		}
	}
	for _, text := range []string{"First of the turn", "Middle of the turn", "Last of the turn"} {
		want := "Copy message: " + text
		if !names[want] {
			t.Errorf("no button named %q: %v", want, names)
		}
	}
	if len(names) != 3 {
		t.Errorf("copy buttons = %d, want one for each of the 3 messages: %v", len(names), names)
	}
}

func TestCopyButtonWaitsForReplyToBeDoneAndRevealed(t *testing.T) {
	done, revealed := ui.NewSignal(false), ui.NewSignal(false)
	reply := &chatMessage{role: "assistant", done: done, revealed: revealed}
	if copyVisible(reply) {
		t.Error("a reply still streaming shows its copy button")
	}
	done.Set(true)
	if copyVisible(reply) {
		t.Error("a reply still fading in shows its copy button")
	}
	revealed.Set(true)
	if !copyVisible(reply) {
		t.Error("a reply done and revealed hides its copy button")
	}
	revealed.Set(false)
	if copyVisible(reply) {
		t.Error("a reply that turned false again keeps its copy button")
	}
	user := &chatMessage{role: "user", done: done, revealed: ui.NewSignal(false)}
	if !copyVisible(user) {
		t.Error("a user's message hides its copy button")
	}
	legacy := &chatMessage{role: "assistant", done: done}
	if !copyVisible(legacy) {
		t.Error("a reply without a reveal signal hides its copy button")
	}
}

func TestTimelineHidesCopyButtonWhileReplyStreams(t *testing.T) {
	app := seededTimelineApp(t, 0, twoTurns())
	reply := app.messages.Peek()[1]
	reply.done = ui.NewSignal(false)
	reply.revealed = ui.NewSignal(false)
	reply.text = ui.NewSignal("Answer one")
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()

	if _, ok := tester.AccessByRole(ui.RoleButton, "Copy message: Question one"); !ok {
		t.Fatal("the user's message hides its copy button")
	}
	if _, ok := tester.AccessByRole(ui.RoleButton, "Copy message: Answer one"); ok {
		t.Fatal("a streaming reply shows its copy button")
	}

	reply.done.Set(true)
	tester.Advance(600 * time.Millisecond)
	tester.Frame()
	if _, ok := tester.AccessByRole(ui.RoleButton, "Copy message: Answer one"); !ok {
		t.Fatal("a finished reply never showed its copy button")
	}
}

func TestArrivedAtTopIsToldFromStayingThere(t *testing.T) {
	cases := []struct {
		name             string
		previousTop, top int
		want             bool
	}{
		{"coming to the top", 12, 0, true},
		{"staying at the top", 0, 0, false},
		{"leaving the top", 0, 4, false},
		{"scrolling within the list", 12, 8, false},
		{"opening at the top", 0, 0, false},
	}
	for _, tc := range cases {
		if got := arrivedAtTop(tc.previousTop, tc.top); got != tc.want {
			t.Errorf("%s: arrivedAtTop(%d, %d) = %v, want %v", tc.name, tc.previousTop, tc.top, got, tc.want)
		}
	}
}

func TestMessageLabelNamesTimeChannelAndSpeaker(t *testing.T) {
	now := time.Now()
	at := time.Date(now.Year(), now.Month(), now.Day(), 9, 24, 0, 0, now.Location())
	cases := []struct {
		name    string
		message *chatMessage
		want    string
	}{
		{"user", &chatMessage{role: "user", source: "telegram", createdAt: at.UnixMilli(), text: ui.NewSignal("Hello")},
			"09:24 Telegram, You: Hello"},
		{"assistant", &chatMessage{role: "assistant", source: "wechat", createdAt: at.UnixMilli(), text: ui.NewSignal("Hi")},
			"09:24 WeChat, Botler: Hi"},
		{"unknown channel", &chatMessage{role: "user", source: "sms", createdAt: at.UnixMilli(), text: ui.NewSignal("Hello")},
			"09:24 sms, You: Hello"},
		{"no channel", &chatMessage{role: "assistant", createdAt: at.UnixMilli(), text: ui.NewSignal("Hi")},
			"09:24 Botler: Hi"},
		{"no text yet", &chatMessage{role: "assistant", source: "desktop", createdAt: at.UnixMilli(), text: ui.NewSignal("")},
			"09:24 Desktop, Botler"},
		{"long text", &chatMessage{role: "user", createdAt: at.UnixMilli(), text: ui.NewSignal(strings.Repeat("x", 80))},
			"09:24 You: " + strings.Repeat("x", 60) + "…"},
	}
	for _, tc := range cases {
		if got := messageLabel(tc.message); got != tc.want {
			t.Errorf("%s: messageLabel = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestChatChannelOfNamesTheChannels(t *testing.T) {
	cases := []struct {
		source string
		label  string
		icon   bool
	}{
		{"telegram", "Telegram", true},
		{"Telegram", "Telegram", true},
		{" wechat ", "WeChat", true},
		{"desktop", "Desktop", true},
		{"cli", "CLI", true},
		{"scheduler", "Scheduler", true},
		{"sms", "sms", false},
		{"", "", false},
	}
	for _, tc := range cases {
		channel := chatChannelOf(tc.source)
		if channel.label != tc.label {
			t.Errorf("chatChannelOf(%q).label = %q, want %q", tc.source, channel.label, tc.label)
		}
		if (channel.icon != nil) != tc.icon {
			t.Errorf("chatChannelOf(%q) has an icon: %v, want %v", tc.source, channel.icon != nil, tc.icon)
		}
	}
}

func TestTimelineResetsItsContextWhenTheMessagesAreReplaced(t *testing.T) {
	app := seededTimelineApp(t, 0, twoTurns())
	app.timelineReachedEnd = true
	app.timelineTopRow = 3
	app.timelinePlace = timelinePlace{known: true, topID: "a-user"}
	app.timelineView.Set(timelineView{mount: 1, top: 2, showJump: true, day: "Today · 2 messages"})
	app.dayDividers["gone"] = ui.Element{}

	app.resetTimelineContext()

	if app.timelineReachedEnd || app.timelineTopRow != 0 {
		t.Errorf("the reader's place was kept: reachedEnd=%v topRow=%d", app.timelineReachedEnd, app.timelineTopRow)
	}
	if app.timelinePlace != (timelinePlace{}) {
		t.Errorf("the reader's place was kept: %+v", app.timelinePlace)
	}
	if got := app.timelineView.Peek(); got != (timelineView{}) {
		t.Errorf("the view state = %+v, want the zero one", got)
	}
	if len(app.dayDividers) != 0 {
		t.Errorf("dividers of messages that are gone were kept: %v", app.dayDividers)
	}
}

func TestLoadOlderTimelineDoesNothingWithoutABackendOrACursor(t *testing.T) {
	app := seededTimelineApp(t, 0, twoTurns())
	app.timelineCursor.Set("")
	app.loadOlderTimeline()
	if app.timelineLoading.Peek() {
		t.Error("loading older messages without a cursor")
	}
	app.timelineCursor.Set("cursor-1")
	app.loadOlderTimeline()
	if app.timelineLoading.Peek() {
		t.Error("loading older messages without a backend")
	}
}

func TestTimelineStaysInsideTheMinimumWindow(t *testing.T) {
	const width, height = 920, 600
	app := seededTimelineApp(t, 0, twoTurns())
	tester := ui.NewTester(app.view, width, height)
	tester.Frame()
	tester.Frame()
	for _, id := range []string{"a-user", "a-bot", "b-user", "b-bot"} {
		withinWindow(t, "timeline node "+id, mustFind(t, tester, "timeline node "+id), width, height)
	}
	for _, text := range []string{"Question one", "Answer one", "Question two", "Answer two"} {
		withinWindow(t, text, mustFind(t, tester, text), width, height)
	}
}

func TestTimelineFitsManyTurnsInTheWindow(t *testing.T) {
	seeds := make([]timelineSeed, 0, 40)
	for i := 0; i < 20; i++ {
		offset := time.Duration(i) * time.Minute
		seeds = append(seeds,
			timelineSeed{id: fmt.Sprintf("u-%02d", i), offset: offset, role: "user", source: "desktop", taskID: fmt.Sprintf("t-%02d", i), text: fmt.Sprintf("Question %d", i)},
			timelineSeed{id: fmt.Sprintf("a-%02d", i), offset: offset + time.Second, role: "assistant", source: "desktop", taskID: fmt.Sprintf("t-%02d", i), text: fmt.Sprintf("Answer %d", i)},
		)
	}
	for _, size := range []struct{ width, height float32 }{{1180, 780}, {920, 600}} {
		app := seededTimelineApp(t, 0, seeds)
		app.scrollLatestOnce = true
		tester := ui.NewTester(app.view, size.width, size.height)
		tester.Frame()
		tester.Frame()
		area, ok := tester.Find("Message Botler")
		if !ok {
			t.Fatal("composer not found")
		}
		withinWindow(t, "composer input", area, size.width, size.height)
		list, ok := tester.AccessByRole(ui.RoleList, "Conversation")
		if !ok {
			t.Fatal("conversation list not found")
		}
		if list.Bounds.Y+list.Bounds.H > area.Y+1 {
			t.Errorf("%.0fx%.0f: the list overlaps the composer: list=%+v input=%+v", size.width, size.height, list.Bounds, area)
		}
		// The times on the rail share one edge, however wide the window.
		var clockX float32
		seenClock := false
		for i := 0; i < 20; i++ {
			rect, ok := tester.Find(fmt.Sprintf("09:%02d", i))
			if !ok {
				continue
			}
			if !seenClock {
				clockX, seenClock = rect.X, true
				continue
			}
			if diff := rect.X - clockX; diff < -0.5 || diff > 0.5 {
				t.Errorf("%.0fx%.0f: a rail time stands at x=%.1f, the first at %.1f", size.width, size.height, rect.X, clockX)
			}
		}
		if !seenClock {
			t.Errorf("%.0fx%.0f: no rail time in view", size.width, size.height)
		}
	}
}

func TestProjectLaneIsStableAndCoversEveryLane(t *testing.T) {
	if got, want := projectLane(" notes "), projectLane("NOTES"); got != want {
		t.Error("project lanes differ by case or surrounding space")
	}
	if got, want := projectLane("notes"), projectLane("notes"); got != want {
		t.Error("the lane of a project changed between calls")
	}
	seen := map[lanePalette]bool{}
	for _, name := range []string{"notes", "vocab", "ledger", "cook", "daily-log", "finance", "fitness", "recipes", "reading", "travel"} {
		seen[projectLane(name)] = true
	}
	if len(seen) != len(lanePalettes) {
		t.Errorf("sample projects use %d lanes, want all %d", len(seen), len(lanePalettes))
	}
	for i, lane := range lanePalettes {
		if !lane.dot.IsSet() || !lane.text.IsSet() || !lane.face.IsSet() || !lane.border.IsSet() {
			t.Errorf("lane %d is missing a color", i)
		}
	}
}

func TestTimelineUserNodeUsesSkyLane(t *testing.T) {
	app := seededTimelineApp(t, 0, twoTurns())
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	tester.Frame()

	node := mustFind(t, tester, "timeline node a-user")
	c := tester.Image().RGBAAt(int(node.X+node.W/2), int(node.Y+node.H/2))
	got := [3]int{int(c.R), int(c.G), int(c.B)}
	want := [3]int{0x2E, 0x78, 0xD2}
	for i := range want {
		if diff := got[i] - want[i]; diff < -3 || diff > 3 {
			t.Errorf("user node pixel = %v, want %v", got, want)
			break
		}
	}
}
