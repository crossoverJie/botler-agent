package main

import (
	"math"
	"reflect"
	"testing"

	"github.com/crossoverJie/botler-agent/internal/logs"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestToolLaneMatchesToolKind(t *testing.T) {
	checks := map[string]lanePalette{
		"read":     lanePalettes[0],
		"history":  lanePalettes[0],
		"write":    lanePalettes[3],
		"edit":     lanePalettes[3],
		"run":      lanePalettes[1],
		"schedule": lanePalettes[4],
		"memory":   lanePalettes[2],
		" READ ":   lanePalettes[0],
	}
	for name, want := range checks {
		got, ok := toolLane(name)
		if !ok || got != want {
			t.Errorf("toolLane(%q) = %+v, %v, want %+v", name, got, ok, want)
		}
	}
	if _, ok := toolLane("clear_conversation_context"); ok {
		t.Error("an unknown tool should keep a neutral chip")
	}
}

func TestStatusColorGroupsOutcomes(t *testing.T) {
	same := func(a, b logs.TaskStatus) bool { return statusColor(a) == statusColor(b) }
	if !same(logs.StatusSuccess, logs.StatusAutoFixed) {
		t.Error("success and auto-fixed should share a color")
	}
	if !same(logs.StatusError, logs.StatusValidationFailed) {
		t.Error("error and validation-failed should share a color")
	}
	if !same(logs.StatusUnknownProject, logs.StatusDuplicate) {
		t.Error("unknown-project and duplicate should share a color")
	}
	if same(logs.StatusSuccess, logs.StatusError) || same(logs.StatusError, logs.StatusUnknownProject) || same(logs.StatusSuccess, logs.StatusUnknownProject) {
		t.Error("success, failure and skipped outcomes should stand apart")
	}
}

func TestActivityToolsKeyEveryTool(t *testing.T) {
	tools := activityTools([]logs.ToolCallLog{
		{ID: "call-1", Name: "read"},
		{Name: "edit"},
		{Name: "edit"},
	})
	if len(tools) != 3 {
		t.Fatalf("activityTools kept %d tools, want 3", len(tools))
	}
	seen := map[string]bool{}
	for _, tool := range tools {
		if tool.key == "" {
			t.Errorf("tool %q has an empty key", tool.tool.Name)
		}
		if seen[tool.key] {
			t.Errorf("tool %q repeats key %q", tool.tool.Name, tool.key)
		}
		seen[tool.key] = true
	}
}

func TestAssistantStatusOnlyShowsAbnormalOutcomes(t *testing.T) {
	status := func(raw string) string {
		return assistantStatus(&chatMessage{status: ui.NewSignal(raw)})
	}
	for _, raw := range []string{"", "success", "ok", "completed", "auto-fixed", "unknown-project", "duplicate"} {
		if got := status(raw); got != "" {
			t.Errorf("assistantStatus(%q) = %q, want no status label", raw, got)
		}
	}
	for _, raw := range []string{"failed", "error", "validation-failed", "cancelled"} {
		if got := status(raw); got == "" {
			t.Errorf("assistantStatus(%q) is empty, want a visible status", raw)
		}
	}
}

func TestSelectionUsesAccentTint(t *testing.T) {
	for name, theme := range map[string]*ui.Theme{"light": botlerLight, "dark": botlerDark} {
		if theme.SurfacePressed == theme.SurfaceHover {
			t.Errorf("%s theme: selected and hover tints are identical", name)
		}
		if theme.SurfacePressed.B <= theme.SurfacePressed.R && theme.SurfacePressed.A > 0 {
			t.Errorf("%s theme: SurfacePressed is not an accent tint: %+v", name, theme.SurfacePressed)
		}
	}
}

func TestTokensCarryLightAndDarkPairs(t *testing.T) {
	v := reflect.ValueOf(tokens)
	typ := v.Type()
	for i := 0; i < v.NumField(); i++ {
		field := v.Field(i)
		color, ok := field.Interface().(s.Color)
		if !ok {
			t.Fatalf("token %s is not a style.Color", typ.Field(i).Name)
		}
		light, dark, paired := color.Pair()
		if !paired {
			t.Errorf("token %s has no light/dark pair", typ.Field(i).Name)
			continue
		}
		if light == dark {
			t.Errorf("token %s is identical in light and dark", typ.Field(i).Name)
		}
	}
}

func TestCoreTokensMeetContrast(t *testing.T) {
	ratio := func(a, b s.Color) float64 {
		la, lb := luminance(a), luminance(b)
		if la < lb {
			la, lb = lb, la
		}
		return (la + 0.05) / (lb + 0.05)
	}
	checks := []struct {
		name        string
		fg, bg      s.Color
		minContrast float64
	}{
		{"text on background", tokens.Text, tokens.Background, 7},
		{"muted text on background", tokens.TextMuted, tokens.Background, 4.5},
		{"text on surface", tokens.Text, tokens.Surface, 7},
		{"accent text on accent", tokens.AccentText, tokens.Accent, 4.5},
	}
	for _, check := range checks {
		for _, dark := range []bool{false, true} {
			got := ratio(tokenColor(check.fg, dark), tokenColor(check.bg, dark))
			if got < check.minContrast {
				t.Errorf("%s (%s): contrast %.2f below %.1f", check.name, appearanceName(dark), got, check.minContrast)
			}
		}
	}
}

func appearanceName(dark bool) string {
	if dark {
		return "dark"
	}
	return "light"
}

func luminance(c s.Color) float64 {
	channel := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.03928 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(c.R) + 0.7152*channel(c.G) + 0.0722*channel(c.B)
}

func TestAppearancePreferenceMapping(t *testing.T) {
	for input, want := range map[string]string{
		"":         "system",
		"system":   "system",
		"light":    "light",
		"dark":     "dark",
		"darkside": "system",
	} {
		if got := normalizeAppearance(input); got != want {
			t.Errorf("normalizeAppearance(%q) = %q, want %q", input, got, want)
		}
	}
	if appearanceSource("light") != mygo.ThemeLight || appearanceSource("dark") != mygo.ThemeDark ||
		appearanceSource("weird") != mygo.ThemeSystem {
		t.Error("appearanceSource did not map the preference to the native theme source")
	}
	if windowBackground != "light-dark(#F6F7F4, #0F1112)" {
		t.Errorf("windowBackground = %q", windowBackground)
	}
}
