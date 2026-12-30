package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo/ui"
)

func TestQuickMessagesStoreRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quick-messages.json")
	items := []quickMessage{
		{ID: "q1", Label: "喝水 830ml", Text: "喝了 830ML 水"},
		{ID: "q2", Text: "早餐吃了两个鸡蛋、一杯牛奶"},
	}
	if err := saveQuickMessages(path, items); err != nil {
		t.Fatalf("save failed: %v", err)
	}
	got := loadQuickMessages(path)
	if len(got) != len(items) {
		t.Fatalf("loaded %d quick messages, want %d: %+v", len(got), len(items), got)
	}
	for i := range items {
		if got[i] != items[i] {
			t.Fatalf("quick message %d = %+v, want %+v", i, got[i], items[i])
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat saved file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("saved file mode = %o, want 600", perm)
	}
}

func TestLoadQuickMessagesMissingAndCorrupt(t *testing.T) {
	dir := t.TempDir()
	if got := loadQuickMessages(filepath.Join(dir, "missing.json")); len(got) != 0 {
		t.Fatalf("missing file loaded %+v, want empty", got)
	}
	path := filepath.Join(dir, "corrupt.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadQuickMessages(path); len(got) != 0 {
		t.Fatalf("corrupt file loaded %+v, want empty", got)
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "{not json" {
		t.Fatalf("corrupt file was modified: %q, %v", raw, err)
	}
}

func TestLoadQuickMessagesNormalizesAndBounds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quick-messages.json")
	longText := strings.Repeat("水", maxQuickMessageTextRunes+20)
	entries := []quickMessage{
		{ID: "q1", Label: "  喝水  ", Text: "  喝了 830ML 水  "},
		{ID: "q2", Text: "   "},
		{ID: "q1", Text: "duplicate id"},
		{ID: "", Text: longText},
	}
	for i := 0; i < maxQuickMessages+5; i++ {
		entries = append(entries, quickMessage{ID: "extra-" + string(rune('a'+i%26)), Text: "phrase"})
	}
	raw, err := json.Marshal(quickMessageFile{Version: 1, Messages: entries})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	got := loadQuickMessages(path)
	if len(got) != maxQuickMessages {
		t.Fatalf("loaded %d entries, want capped at %d", len(got), maxQuickMessages)
	}
	if got[0].Label != "喝水" || got[0].Text != "喝了 830ML 水" {
		t.Fatalf("first entry not trimmed: %+v", got[0])
	}
	if got[1].ID == "" {
		t.Fatalf("missing id was not generated: %+v", got[1])
	}
	if n := len([]rune(got[1].Text)); n > maxQuickMessageTextRunes {
		t.Fatalf("overlong text kept %d runes, want <= %d", n, maxQuickMessageTextRunes)
	}
}

func TestCleanQuickMessageInput(t *testing.T) {
	label, text, err := cleanQuickMessageInput("  喝水  ", "  喝了 830ML 水  ")
	if err != nil {
		t.Fatalf("valid input rejected: %v", err)
	}
	if label != "喝水" || text != "喝了 830ML 水" {
		t.Fatalf("cleaned input = %q / %q", label, text)
	}
	if _, _, err := cleanQuickMessageInput("", "  "); err == nil {
		t.Fatal("empty message text was accepted")
	}
	if _, _, err := cleanQuickMessageInput(strings.Repeat("a", maxQuickMessageLabelRunes+1), "text"); err == nil {
		t.Fatal("overlong label was accepted")
	}
	if _, _, err := cleanQuickMessageInput("", strings.Repeat("a", maxQuickMessageTextRunes+1)); err == nil {
		t.Fatal("overlong text was accepted")
	}
}

func TestQuickMessageChipLabel(t *testing.T) {
	if got := quickMessageChipLabel(quickMessage{Label: " 早餐 ", Text: "一长段内容"}); got != "早餐" {
		t.Fatalf("label chip = %q, want 早餐", got)
	}
	long := strings.Repeat("水", quickMessageChipMaxRunes+5)
	got := quickMessageChipLabel(quickMessage{Text: long})
	if !strings.HasSuffix(got, "…") || len([]rune(got)) != quickMessageChipMaxRunes+1 {
		t.Fatalf("unlabeled chip = %q", got)
	}
}

func quickMessagesTestApp(t *testing.T, online bool, items ...quickMessage) *desktopApp {
	t.Helper()
	app := seededTimelineApp(t, 0, nil)
	if online {
		app.client = desktopclient.NewClient("http://127.0.0.1:1", "", nil)
		app.conn.Set("External backend")
	}
	if len(items) > 0 {
		app.quickMessages.Set(items)
	}
	return app
}

func TestQuickMessageChipFillsComposer(t *testing.T) {
	app := quickMessagesTestApp(t, true, quickMessage{ID: "q1", Label: "喝水 830ml", Text: "喝了 830ML 水"})
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	if !tester.HasText("喝水 830ml") {
		t.Fatalf("quick message chip not rendered: %v", tester.Texts())
	}
	if err := tester.Click("喝水 830ml"); err != nil {
		t.Fatalf("click quick message chip: %v", err)
	}
	if got := app.draft.Get(); got != "喝了 830ML 水" {
		t.Fatalf("draft after chip click = %q, want %q", got, "喝了 830ML 水")
	}
}

func TestQuickMessagesHiddenWhenNoneSaved(t *testing.T) {
	app := quickMessagesTestApp(t, true)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	if tester.HasText("喝了 830ML 水") {
		t.Fatalf("unexpected quick message text in %v", tester.Texts())
	}
	if _, ok := tester.Find("喝水 830ml"); ok {
		t.Fatal("quick message chip rendered with no saved messages")
	}
}

func TestInsertQuickMessageKeepsDraftAndAvoidsDuplicates(t *testing.T) {
	app := quickMessagesTestApp(t, true)
	msg := quickMessage{ID: "q1", Text: "喝了 830ML 水"}

	app.draft.Set("")
	app.insertQuickMessage(msg)
	if got := app.draft.Get(); got != msg.Text {
		t.Fatalf("empty draft after insert = %q, want %q", got, msg.Text)
	}

	app.draft.Set("今天天气不错")
	app.insertQuickMessage(msg)
	want := "今天天气不错\n喝了 830ML 水"
	if got := app.draft.Get(); got != want {
		t.Fatalf("draft after append = %q, want %q", got, want)
	}

	app.insertQuickMessage(msg)
	if got := app.draft.Get(); got != want {
		t.Fatalf("duplicate insert changed draft: %q", got)
	}

	// A phrase that merely occurs inside another word is not a duplicate.
	app.draft.Set("今天记得喝水吗？")
	app.insertQuickMessage(quickMessage{ID: "q2", Text: "喝水"})
	if got := app.draft.Get(); got != "今天记得喝水吗？\n喝水" {
		t.Fatalf("substring draft after insert = %q", got)
	}
}

func TestInsertQuickMessageDisabledWhenOfflineOrBusy(t *testing.T) {
	app := quickMessagesTestApp(t, false)
	msg := quickMessage{ID: "q1", Text: "喝了 830ML 水"}
	app.draft.Set("")
	app.insertQuickMessage(msg)
	if got := app.draft.Get(); got != "" {
		t.Fatalf("offline insert changed draft: %q", got)
	}

	app = quickMessagesTestApp(t, true)
	app.streaming.Set(true)
	app.insertQuickMessage(msg)
	if got := app.draft.Get(); got != "" {
		t.Fatalf("insert while streaming changed draft: %q", got)
	}
}

func TestQuickMessagesManagerAddsEditsDeletesAndPersists(t *testing.T) {
	app := quickMessagesTestApp(t, true)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()

	if err := tester.Click("Quick messages"); err != nil {
		t.Fatalf("open quick messages manager: %v", err)
	}
	tester.Frame()
	if !app.quickManagerOpen.Peek() {
		t.Fatal("manager dialog did not open")
	}
	if !tester.HasText("Add") {
		t.Fatalf("Add button has no visible text: %v", tester.Texts())
	}

	// Adding with empty text surfaces an error and saves nothing.
	if err := tester.Click("Add"); err != nil {
		t.Fatalf("click Add: %v", err)
	}
	tester.Frame()
	if app.quickFormError.Peek() == "" {
		t.Fatal("empty text did not report an error")
	}
	if len(app.quickMessages.Peek()) != 0 {
		t.Fatalf("empty text was saved: %+v", app.quickMessages.Peek())
	}

	app.quickFormLabel.Set("喝水 830ml")
	app.quickFormText.Set("喝了 830ML 水")
	tester.Frame()
	if err := tester.Click("Add"); err != nil {
		t.Fatalf("click Add with text: %v", err)
	}
	tester.Frame()
	items := app.quickMessages.Peek()
	if len(items) != 1 || items[0].Label != "喝水 830ml" || items[0].Text != "喝了 830ML 水" {
		t.Fatalf("saved quick messages = %+v", items)
	}
	if app.quickFormError.Peek() != "" || app.quickFormText.Peek() != "" {
		t.Fatalf("form not reset after save: err=%q text=%q", app.quickFormError.Peek(), app.quickFormText.Peek())
	}
	persisted := loadQuickMessages(desktopclient.QuickMessagesPath())
	if len(persisted) != 1 || persisted[0].Text != "喝了 830ML 水" {
		t.Fatalf("persisted quick messages = %+v", persisted)
	}

	// Edit loads the phrase into the form and saves the change.
	if err := tester.Click("Edit quick message: 喝水 830ml"); err != nil {
		t.Fatalf("click Edit: %v", err)
	}
	tester.Frame()
	if app.quickFormID.Peek() == "" || app.quickFormText.Peek() != "喝了 830ML 水" {
		t.Fatalf("edit did not load the form: id=%q text=%q", app.quickFormID.Peek(), app.quickFormText.Peek())
	}
	app.quickFormText.Set("喝了 500ML 水")
	tester.Frame()
	if err := tester.Click("Save"); err != nil {
		t.Fatalf("click Save: %v", err)
	}
	tester.Frame()
	if got := app.quickMessages.Peek(); len(got) != 1 || got[0].Text != "喝了 500ML 水" {
		t.Fatalf("quick messages after edit = %+v", got)
	}

	// Delete removes the phrase from memory and from disk.
	if err := tester.Click("Delete quick message: 喝水 830ml"); err != nil {
		t.Fatalf("click Delete: %v", err)
	}
	tester.Frame()
	if got := app.quickMessages.Peek(); len(got) != 0 {
		t.Fatalf("quick messages after delete = %+v", got)
	}
	if persisted := loadQuickMessages(desktopclient.QuickMessagesPath()); len(persisted) != 0 {
		t.Fatalf("persisted quick messages after delete = %+v", persisted)
	}
}

func TestQuickMessagesComposerFitsMinimumWindow(t *testing.T) {
	app := seededChatApp(t, 40)
	app.client = desktopclient.NewClient("http://127.0.0.1:1", "", nil)
	app.conn.Set("External backend")
	app.quickMessages.Set([]quickMessage{
		{ID: "q1", Label: "喝水 830ml", Text: "喝了 830ML 水"},
		{ID: "q2", Label: "常规早餐", Text: "早餐吃了两个鸡蛋、一杯牛奶、一片全麦面包"},
		{ID: "q3", Label: "跑步 5km", Text: "今天跑步 5 公里"},
		{ID: "q4", Label: "晚餐", Text: "晚餐吃了鸡胸肉和西兰花"},
	})
	tester := ui.NewTester(app.view, 920, 600)
	tester.Frame()
	tester.Frame()
	area, ok := tester.Find("Message Botler")
	if !ok {
		t.Fatalf("composer input not found: %v", tester.Texts())
	}
	withinWindow(t, "composer input", area, 920, 600)
	if area.Y+area.H > 599 {
		t.Fatalf("composer input is cut off at the bottom: %+v", area)
	}
	list, ok := tester.AccessByRole(ui.RoleList, "Conversation")
	if !ok {
		t.Fatal("conversation list not found")
	}
	if list.Bounds.Y+list.Bounds.H > area.Y+1 {
		t.Fatalf("conversation list overlaps the composer: list=%+v input=%+v", list.Bounds, area)
	}
}

func TestQuickMessagesManyChipsStayOnOneScrollableRow(t *testing.T) {
	app := seededChatApp(t, 40)
	app.client = desktopclient.NewClient("http://127.0.0.1:1", "", nil)
	app.conn.Set("External backend")
	items := make([]quickMessage, 0, maxQuickMessages)
	for i := 0; i < maxQuickMessages; i++ {
		label := "很长很长的快捷短语标签 " + string(rune('A'+i%26)) + string(rune('a'+i/26))
		items = append(items, quickMessage{ID: "q" + string(rune('a'+i)), Label: label, Text: "喝了一次水 " + label})
	}
	app.quickMessages.Set(items)
	tester := ui.NewTester(app.view, 920, 600)
	tester.Frame()
	tester.Frame()
	first, ok := tester.AccessByRole(ui.RoleButton, "Fill input with: "+items[0].Label)
	if !ok {
		t.Fatalf("first chip not found: %v", tester.Texts())
	}
	last, ok := tester.AccessByRole(ui.RoleButton, "Fill input with: "+items[len(items)-1].Label)
	if !ok {
		t.Fatal("last chip not found")
	}
	if first.Bounds.Y != last.Bounds.Y {
		t.Fatalf("chips wrapped into several rows: first=%+v last=%+v", first.Bounds, last.Bounds)
	}
	area, ok := tester.Find("Message Botler")
	if !ok {
		t.Fatalf("composer input not found: %v", tester.Texts())
	}
	withinWindow(t, "composer input", area, 920, 600)
	list, ok := tester.AccessByRole(ui.RoleList, "Conversation")
	if !ok {
		t.Fatal("conversation list not found")
	}
	if list.Bounds.Y+list.Bounds.H > area.Y+1 {
		t.Fatalf("conversation list overlaps the composer: list=%+v input=%+v", list.Bounds, area)
	}
}

func TestQuickMessagesManagerFitsMinimumWindowWithManyPhrases(t *testing.T) {
	items := make([]quickMessage, 0, maxQuickMessages)
	for i := 0; i < maxQuickMessages; i++ {
		label := "快捷短语 " + string(rune('A'+i%26)) + string(rune('a'+i/26))
		items = append(items, quickMessage{ID: "q" + string(rune('a'+i)), Label: label, Text: "喝了一次水 " + label})
	}
	app := quickMessagesTestApp(t, true, items...)
	tester := ui.NewTester(app.view, 920, 600)
	tester.Frame()
	app.openQuickManager()
	tester.Frame()
	tester.Frame()
	add, ok := tester.Find("Add")
	if !ok {
		t.Fatalf("Add button not found: %v", tester.Texts())
	}
	withinWindow(t, "Add button", add, 920, 600)
	if err := tester.Click("Add"); err != nil {
		t.Fatalf("Add button is not clickable: %v", err)
	}
}
