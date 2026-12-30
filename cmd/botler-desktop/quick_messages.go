package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/crossoverJie/botler-agent/internal/version"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Quick messages are the desktop's saved chat phrases: clicking a chip in
// the composer fills its text into the input, where the user can edit it
// and send it as usual. They live only on this computer, under the
// desktop config directory, and never change what the backend receives.
const (
	quickMessagesVersion      = 1
	maxQuickMessages          = 20
	maxQuickMessageTextRunes  = 500
	maxQuickMessageLabelRunes = 40
	// quickMessageChipMaxRunes bounds the chip text when no short label
	// was given, so a long sentence still fits the composer.
	quickMessageChipMaxRunes = 24
)

// quickMessage is one saved phrase. Label is the optional chip caption;
// empty falls back to a shortened Text.
type quickMessage struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
	Text  string `json:"text"`
}

type quickMessageFile struct {
	Version  int            `json:"version"`
	Messages []quickMessage `json:"messages"`
}

// quickMessageChipLabel is the caption a chip shows for m.
func quickMessageChipLabel(m quickMessage) string {
	if label := strings.TrimSpace(m.Label); label != "" {
		return label
	}
	flat := strings.Join(strings.Fields(m.Text), " ")
	runes := []rune(flat)
	if len(runes) > quickMessageChipMaxRunes {
		return string(runes[:quickMessageChipMaxRunes]) + "…"
	}
	return flat
}

// cleanQuickMessageInput validates a phrase typed into the manager form.
func cleanQuickMessageInput(label, text string) (string, string, error) {
	label = strings.TrimSpace(label)
	text = strings.TrimSpace(text)
	if text == "" {
		return "", "", errors.New("message text is required")
	}
	if utf8.RuneCountInString(text) > maxQuickMessageTextRunes {
		return "", "", fmt.Errorf("message text is limited to %d characters", maxQuickMessageTextRunes)
	}
	if utf8.RuneCountInString(label) > maxQuickMessageLabelRunes {
		return "", "", fmt.Errorf("label is limited to %d characters", maxQuickMessageLabelRunes)
	}
	return label, text, nil
}

// normalizeQuickMessage trims and bounds one stored phrase, dropping it
// when it has no text.
func normalizeQuickMessage(m quickMessage) (quickMessage, bool) {
	m.ID = strings.TrimSpace(m.ID)
	m.Label = strings.TrimSpace(m.Label)
	m.Text = strings.TrimSpace(m.Text)
	if m.Text == "" {
		return quickMessage{}, false
	}
	if runes := []rune(m.Text); len(runes) > maxQuickMessageTextRunes {
		m.Text = strings.TrimSpace(string(runes[:maxQuickMessageTextRunes]))
	}
	if runes := []rune(m.Label); len(runes) > maxQuickMessageLabelRunes {
		m.Label = strings.TrimSpace(string(runes[:maxQuickMessageLabelRunes]))
	}
	if m.ID == "" {
		m.ID = version.NewID()
	}
	return m, true
}

// loadQuickMessages reads the saved phrases. A missing file is an empty
// list; a corrupt one is logged and treated as empty without touching the
// file, so the user can repair it.
func loadQuickMessages(path string) []quickMessage {
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("[desktop] quick messages unreadable: %v", err)
		}
		return []quickMessage{}
	}
	var file quickMessageFile
	if err := json.Unmarshal(raw, &file); err != nil {
		log.Printf("[desktop] quick messages corrupt: %v", err)
		return []quickMessage{}
	}
	items := make([]quickMessage, 0, len(file.Messages))
	seen := map[string]bool{}
	for _, entry := range file.Messages {
		normalized, ok := normalizeQuickMessage(entry)
		if !ok || seen[normalized.ID] {
			continue
		}
		seen[normalized.ID] = true
		items = append(items, normalized)
		if len(items) == maxQuickMessages {
			break
		}
	}
	return items
}

// saveQuickMessages writes the phrases atomically with owner-only
// permissions, like the other desktop config files.
func saveQuickMessages(path string, items []quickMessage) error {
	if items == nil {
		items = []quickMessage{}
	}
	raw, err := json.MarshalIndent(quickMessageFile{Version: quickMessagesVersion, Messages: items}, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return config.WriteFileAtomic(path, raw, 0o600)
}

var (
	// quickChipsStyle keeps the chips on one line, scrolling sideways
	// when there are more (or longer) phrases than the composer fits, so
	// the row never grows into the conversation.
	quickChipsStyle = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Align(s.Center),
		s.Gap(6), s.NoShrink(true))
	quickChipStyle = s.Of(s.Height(26), s.Padding(0, 10), s.Radius(999), s.Direction(s.Horizontal), s.Align(s.Center),
		s.Gap(4), s.MinWidth(0), s.NoShrink(true), s.Background(tokens.SurfaceHover), s.BorderWidth(1),
		s.BorderColor(tokens.Border), s.Hover(s.Background(tokens.SurfacePressed)),
		s.Pressed(s.Background(tokens.Pressed)), motionColors)

	quickManagerRowStyle = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Padding(6, 8),
		s.Radius(8), s.Background(tokens.Surface), s.BorderWidth(1), s.BorderColor(tokens.Border), s.NoShrink(true))
)

// quickMessagesDisabled mirrors the composer input: phrases only fill an
// input the user could actually edit and send.
func (a *desktopApp) quickMessagesDisabled() bool {
	return !a.isOnline() || a.streaming.Get() || a.sending.Get()
}

// quickMessagesBarView draws the phrase chips above the chat input. The
// row is hidden until the user has saved at least one phrase.
func (a *desktopApp) quickMessagesBarView() {
	ui.Show(func() bool { return len(a.quickMessages.Get()) > 0 }, func() {
		ui.Row().Style(quickChipsStyle).Label("Quick messages").Children(func() {
			ui.For(a.quickMessages, func(m quickMessage) string { return m.ID }, func(m quickMessage) {
				label := quickMessageChipLabel(m)
				btn := ui.ButtonBase().Label("Fill input with: " + label).
					Tooltip("Fill into the input: " + m.Text).
					Disabled(a.quickMessagesDisabled).
					OnClick(func() { a.insertQuickMessage(m) }).
					Style(quickChipStyle)
				btn.Children(func() {
					ui.Text(label).Style(rem(12), s.TextColor(tokens.Text), s.SingleLine(true))
				})
			})
		})
	})
}

// insertQuickMessage fills the phrase into the composer. An existing
// draft is kept and the phrase appended on a new line; a phrase already
// in the draft is not added twice.
func (a *desktopApp) insertQuickMessage(m quickMessage) {
	if a.quickMessagesDisabled() {
		return
	}
	text := strings.TrimSpace(m.Text)
	if text == "" {
		return
	}
	current := a.draft.Peek()
	switch {
	case strings.TrimSpace(current) == "":
		a.draft.Set(text)
	case !draftContainsQuickMessage(current, text):
		a.draft.Set(strings.TrimRight(current, " \t\n") + "\n" + text)
	}
	if a.composerInput != nil {
		a.composerInput.Focus()
	}
}

// draftContainsQuickMessage reports whether the draft already holds text
// as a whole line (or a block of whole lines for a multiline phrase), so
// a phrase is not added twice without ignoring phrases that merely occur
// inside other words.
func draftContainsQuickMessage(current, text string) bool {
	if strings.Contains(text, "\n") {
		return strings.Contains("\n"+strings.TrimSpace(current)+"\n", "\n"+text+"\n")
	}
	for _, line := range strings.Split(current, "\n") {
		if strings.TrimSpace(line) == text {
			return true
		}
	}
	return false
}

// openQuickManager opens the manager dialog with an empty form.
func (a *desktopApp) openQuickManager() {
	a.resetQuickForm()
	a.quickManagerOpen.Set(true)
}

func (a *desktopApp) closeQuickManager() {
	a.quickFormError.Set("")
	a.quickManagerOpen.Set(false)
}

func (a *desktopApp) resetQuickForm() {
	a.quickFormID.Set("")
	a.quickFormLabel.Set("")
	a.quickFormText.Set("")
	a.quickFormError.Set("")
}

// editQuickMessage loads an existing phrase into the manager form.
func (a *desktopApp) editQuickMessage(id string) {
	for _, m := range a.quickMessages.Peek() {
		if m.ID == id {
			a.quickFormID.Set(m.ID)
			a.quickFormLabel.Set(m.Label)
			a.quickFormText.Set(m.Text)
			a.quickFormError.Set("")
			return
		}
	}
}

// saveQuickMessage adds or updates the phrase in the form and persists it.
func (a *desktopApp) saveQuickMessage() {
	label, text, err := cleanQuickMessageInput(a.quickFormLabel.Peek(), a.quickFormText.Peek())
	if err != nil {
		a.quickFormError.Set(err.Error())
		return
	}
	items := append([]quickMessage(nil), a.quickMessages.Peek()...)
	if id := a.quickFormID.Peek(); id == "" {
		if len(items) >= maxQuickMessages {
			a.quickFormError.Set(fmt.Sprintf("You can keep up to %d quick messages.", maxQuickMessages))
			return
		}
		items = append(items, quickMessage{ID: version.NewID(), Label: label, Text: text})
	} else {
		found := false
		for i := range items {
			if items[i].ID == id {
				items[i].Label = label
				items[i].Text = text
				found = true
				break
			}
		}
		if !found {
			a.quickFormError.Set("This quick message no longer exists.")
			return
		}
	}
	if err := saveQuickMessages(desktopclient.QuickMessagesPath(), items); err != nil {
		a.quickFormError.Set("Could not save: " + err.Error())
		return
	}
	a.quickMessages.Set(items)
	a.resetQuickForm()
}

func (a *desktopApp) deleteQuickMessage(id string) {
	items := make([]quickMessage, 0, len(a.quickMessages.Peek()))
	for _, m := range a.quickMessages.Peek() {
		if m.ID != id {
			items = append(items, m)
		}
	}
	if err := saveQuickMessages(desktopclient.QuickMessagesPath(), items); err != nil {
		a.quickFormError.Set("Could not save: " + err.Error())
		return
	}
	a.quickMessages.Set(items)
	if a.quickFormID.Peek() == id {
		a.resetQuickForm()
	}
}

// quickMessagesDialogView is the manager: the saved phrases with Edit
// and Delete, and a form to add or edit one. It is opened from the
// composer toolbar so it sits next to where the chips are used.
func (a *desktopApp) quickMessagesDialogView() {
	ui.DialogBase(a.quickManagerOpen, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(tokens.Backdrop), s.Padding(24))
		panel.Style(s.Width(520), s.MaxWidth(s.Percent(100)), s.MaxHeight(s.Percent(100)), s.Padding(18), s.Gap(12),
			s.Radius(12), s.BorderWidth(1), s.BorderColor(tokens.PanelBorder), s.Shadow(shadowDialog),
			motionDialog, dialogEnter, dialogExit)
		surface(panel, tokens.Sheet)
		ui.Row().Style(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text("Quick messages").Style(rem(15), s.FontWeight(s.Semibold), s.TextColor(tokens.Text))
				ui.Text("Click a chip above the chat input to fill it in.").Style(settingRowDetailStyle)
			})
			iconButton(icons.close, "Close quick messages", a.closeQuickManager)
		})
		ui.Show(func() bool { return len(a.quickMessages.Get()) == 0 }, func() {
			ui.Text("No quick messages yet. Add one below.").Style(smallMutedStyle)
		})
		ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(240), s.MinHeight(0)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				ui.For(a.quickMessages, func(m quickMessage) string { return m.ID }, func(m quickMessage) {
					label := quickMessageChipLabel(m)
					ui.Row().Style(quickManagerRowStyle).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
							ui.Text(label).Style(settingRowTitleStyle, s.SingleLine(true))
							ui.Text(m.Text).Style(smallMutedStyle, s.SingleLine(true)).Tooltip(m.Text)
						})
						ui.Button("Edit").Label("Edit quick message: " + label).
							OnClick(func() { a.editQuickMessage(m.ID) })
						iconButtonSized(icons.trash, "Delete quick message: "+label,
							func() { a.deleteQuickMessage(m.ID) }, iconBtnSm, iconGlyphSm)
					})
				})
			})
		})
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Text(func() string {
				if a.quickFormID.Get() == "" {
					return "Add quick message"
				}
				return "Edit quick message"
			}).Style(sectionTitleStyle)
			labelInput := ui.TextInput(a.quickFormLabel).
				Placeholder("Short chip caption (optional)").
				MaxLength(maxQuickMessageLabelRunes).
				OnSubmit(a.saveQuickMessage)
			labelInput.Label("Quick message label").Style(fieldInputStyle)
			textInput := ui.TextInput(a.quickFormText).
				Placeholder("Message to fill into the input").
				MaxLength(maxQuickMessageTextRunes).
				OnSubmit(a.saveQuickMessage)
			textInput.Label("Quick message text").Style(fieldInputStyle)
			ui.Show(func() bool { return a.quickFormError.Get() != "" }, func() {
				ui.Text(a.quickFormError).Style(rem(12), s.TextColor(tokens.Danger))
			})
			ui.Row().Style(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Show(func() bool { return a.quickFormID.Get() != "" }, func() {
					ui.Button("Cancel").OnClick(a.resetQuickForm)
				})
				actionLabel := func() string {
					if a.quickFormID.Get() == "" {
						return "Add"
					}
					return "Save"
				}
				btn := ui.PrimaryButton("").Label(actionLabel).OnClick(a.saveQuickMessage)
				btn.Children(func() {
					ui.Text(actionLabel).Style(s.NoWrap(true))
				})
			})
		})
	})
}
