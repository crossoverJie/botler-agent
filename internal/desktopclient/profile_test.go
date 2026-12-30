package desktopclient

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateRemoteEndpoint(t *testing.T) {
	for _, valid := range []string{"botler-me", "botler-me:8901", "botler://botler-me:9001"} {
		if err := ValidateRemoteEndpoint(valid); err != nil {
			t.Errorf("ValidateRemoteEndpoint(%q) = %v", valid, err)
		}
	}
	for _, invalid := range []string{"", "http://botler-me:8901", "127.0.0.1:8901", "localhost:8901", "botler-me/path", "botler-me:bad", "botler-me:", "botler-me:99999999999999999999", "999.999.999.999:8901"} {
		if err := ValidateRemoteEndpoint(invalid); err == nil {
			t.Errorf("ValidateRemoteEndpoint(%q) accepted invalid endpoint", invalid)
		}
	}
}

func TestProfileRoundTrip(t *testing.T) {
	t.Setenv("BOTLER_DESKTOP_CONFIG_DIR", t.TempDir())
	if missing, err := LoadProfile(); err != nil || missing.Role != RoleServerLocal {
		t.Fatalf("missing profile defaults = %+v, err = %v", missing, err)
	}
	if err := os.WriteFile(ProfilePath(), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if defaulted, err := LoadProfile(); err != nil || defaulted.WindowWidth != 1180 ||
		defaulted.WindowHeight != 780 || defaulted.Role != RoleServerLocal || defaulted.Appearance != "system" {
		t.Fatalf("empty profile must receive defaults: %+v, err=%v", defaulted, err)
	}
	profile := DefaultProfile()
	profile.Role = RoleServerApp
	profile.ExposeViaTailscale = true
	profile.RemoteEndpoint = "botler-cj:8901"
	profile.TailscaleClient = "botler-office"
	profile.TailscaleNode = "botler-home"
	profile.TailscaleOwner = "owner@example.com"
	profile.DataRoot = "/tmp/data"
	profile.HiddenAgents = []string{"pi", "copilot"}
	profile.Appearance = "dark"
	profile.ShowStatusBar = true
	profile.WindowWidth = 1300
	if err := SaveProfile(profile); err != nil {
		t.Fatal(err)
	}
	got, err := LoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	if got.Role != RoleServerApp || !got.ExposeViaTailscale ||
		got.TailscaleNode != "botler-home" || got.TailscaleOwner != "owner@example.com" ||
		got.RemoteEndpoint != "botler-cj:8901" || got.TailscaleClient != "botler-office" ||
		got.DataRoot != "/tmp/data" || len(got.HiddenAgents) != 2 || got.HiddenAgents[0] != "pi" || got.HiddenAgents[1] != "copilot" ||
		got.Appearance != "dark" || !got.ShowStatusBar || got.WindowWidth != 1300 {
		t.Fatalf("profile round trip mismatch: %+v", got)
	}
	t.Setenv("BOTLER_CONFIG_DIR", got.ConfigDir)
	env := got.HelperEnv()
	found := map[string]bool{}
	for _, item := range env {
		if item == "DESKTOP_TSNET_ENABLED=1" || item == "DESKTOP_TSNET_HOSTNAME=botler-home" ||
			item == "DESKTOP_TSNET_OWNER=owner@example.com" {
			found[item] = true
		}
	}
	if len(found) != 3 {
		t.Fatalf("helper env missing tsnet values: %v", env)
	}
}

func TestHelperEnvOnlyExposesTailscaleInServerAppRole(t *testing.T) {
	t.Setenv("BOTLER_CONFIG_DIR", t.TempDir())
	for _, role := range []string{RoleServerLocal, RoleClient} {
		profile := DefaultProfile()
		profile.Role = role
		profile.ExposeViaTailscale = true
		enabled := false
		for _, item := range profile.HelperEnv() {
			if item == "DESKTOP_TSNET_ENABLED=1" {
				enabled = true
			}
		}
		if enabled {
			t.Fatalf("role %s must not enable helper tsnet exposure", role)
		}
	}
}

func TestUnknownRoleFallsBackToLocalServer(t *testing.T) {
	t.Setenv("BOTLER_DESKTOP_CONFIG_DIR", t.TempDir())
	if err := os.WriteFile(ProfilePath(), []byte(`{"role":"legacy-connect"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	profile, err := LoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	if profile.Role != RoleServerLocal {
		t.Fatalf("role = %q, want %q", profile.Role, RoleServerLocal)
	}
}

func TestProfileErrorPaths(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BOTLER_DESKTOP_CONFIG_DIR", dir)
	if err := os.WriteFile(ProfilePath(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadProfile(); err == nil {
		t.Fatal("malformed profile must fail")
	}
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BOTLER_DESKTOP_CONFIG_DIR", blocker)
	if err := SaveProfile(DefaultProfile()); err == nil {
		t.Fatal("saving under a file path must fail")
	}
}

func TestProfileReadsDataRootFromBackendDotEnv(t *testing.T) {
	backendDir := t.TempDir()
	t.Setenv("BOTLER_DESKTOP_CONFIG_DIR", t.TempDir())
	t.Setenv("BOTLER_CONFIG_DIR", backendDir)
	t.Setenv("DATA_ROOT", "")
	if err := os.WriteFile(filepath.Join(backendDir, ".env"), []byte("DATA_ROOT=/tmp/from-backend-env\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	profile, err := LoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	if profile.DataRoot != "/tmp/from-backend-env" {
		t.Fatalf("data root = %q, want value from backend .env", profile.DataRoot)
	}
	if profile.RuntimeFile != filepath.Join(backendDir, "desktop-runtime.json") {
		t.Fatalf("runtime file = %q", profile.RuntimeFile)
	}
}

func TestHelperEnvDoesNotPassEmptyDataRoot(t *testing.T) {
	t.Setenv("DATA_ROOT", "/must-not-leak")
	profile := DefaultProfile()
	profile.ConfigDir = t.TempDir()
	profile.DataRoot = ""
	for _, item := range profile.HelperEnv() {
		if strings.HasPrefix(item, "DATA_ROOT=") {
			t.Fatalf("empty profile data root leaked into helper env: %q", item)
		}
	}
}

func TestUtilityPathsAndAPIError(t *testing.T) {
	t.Setenv("BOTLER_DESKTOP_CONFIG_DIR", t.TempDir())
	if ClientNodeStateDir() == "" {
		t.Fatal("desktop utility paths must not be empty")
	}
	if got := (&APIError{Status: 500}).Error(); got == "" {
		t.Fatal("APIError without message must still format status")
	}
	if got := (&APIError{Status: 400, Message: "bad"}).Error(); got != "bad" {
		t.Fatalf("APIError message = %q", got)
	}
	for _, value := range []string{"127.0.0.1", "127.0.0.256", "not-an-ip"} {
		_ = isIP(value)
	}
	var nilConnector *RemoteConnector
	if nilConnector.Client() != nil {
		t.Fatal("nil connector must return nil client")
	}
	nilConnector.Close()
	if _, err := ConnectRemote(t.Context(), Profile{RemoteEndpoint: "http://bad"}, ConnectCallbacks{}); err == nil {
		t.Fatal("invalid remote endpoint must fail before tsnet startup")
	}
	var apiErr *APIError
	if !errors.As(&APIError{Status: 500}, &apiErr) {
		t.Fatal("APIError must satisfy errors.As")
	}
}

func TestNormalizeDisplayName(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"", ""},
		{"   ", ""},
		{"  Alice  ", "Alice"},
		{"Alice\nBob", "Alice Bob"},
		{"A\tB\x00C", "A BC"},
		{"张三", "张三"},
		{strings.Repeat("x", 50), strings.Repeat("x", MaxDisplayNameRunes)},
	}
	for _, tc := range cases {
		if got := NormalizeDisplayName(tc.in); got != tc.want {
			t.Errorf("NormalizeDisplayName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestProfileIdentityRoundTrip(t *testing.T) {
	t.Setenv("BOTLER_DESKTOP_CONFIG_DIR", t.TempDir())
	if AvatarImagePath() != filepath.Join(DesktopConfigDir(), "avatar.png") {
		t.Fatalf("AvatarImagePath = %q, want under the desktop config dir", AvatarImagePath())
	}
	profile := DefaultProfile()
	profile.DisplayName = "  Alice \n "
	profile.AvatarKind = AvatarKindPreset
	profile.AvatarPreset = "cat"
	if err := SaveProfile(profile); err != nil {
		t.Fatal(err)
	}
	got, err := LoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	if got.DisplayName != "Alice" || got.AvatarKind != AvatarKindPreset || got.AvatarPreset != "cat" {
		t.Fatalf("identity round trip = %q %q/%q", got.DisplayName, got.AvatarKind, got.AvatarPreset)
	}

	profile.AvatarKind = AvatarKindImage
	profile.AvatarPreset = "cat"
	if err := SaveProfile(profile); err != nil {
		t.Fatal(err)
	}
	if got, err = LoadProfile(); err != nil || got.AvatarKind != AvatarKindImage || got.AvatarPreset != "" {
		t.Fatalf("image avatar normalized to %q/%q, err=%v", got.AvatarKind, got.AvatarPreset, err)
	}

	profile.AvatarKind = "bogus"
	profile.AvatarPreset = "cat"
	if err := SaveProfile(profile); err != nil {
		t.Fatal(err)
	}
	if got, err = LoadProfile(); err != nil || got.AvatarKind != "" || got.AvatarPreset != "" {
		t.Fatalf("unknown avatar kind normalized to %q/%q, err=%v", got.AvatarKind, got.AvatarPreset, err)
	}
}

func TestDataHomeSourceDefaultsToBackend(t *testing.T) {
	t.Setenv("BOTLER_DESKTOP_CONFIG_DIR", t.TempDir())
	if got := DefaultProfile().DataHomeSource; got != DataHomeBackend {
		t.Fatalf("DefaultProfile DataHomeSource = %q, want backend", got)
	}
	if err := os.WriteFile(ProfilePath(), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	profile, err := LoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	if profile.DataHomeSource != DataHomeBackend {
		t.Fatalf("empty config DataHomeSource = %q, want backend", profile.DataHomeSource)
	}
	profile.DataHomeSource = DataHomeLocal
	if err := SaveProfile(profile); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.DataHomeSource != DataHomeLocal {
		t.Fatalf("reloaded DataHomeSource = %q, want local", reloaded.DataHomeSource)
	}
	profile.DataHomeSource = "bogus"
	if err := SaveProfile(profile); err != nil {
		t.Fatal(err)
	}
	reloaded, err = LoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.DataHomeSource != DataHomeBackend {
		t.Fatalf("invalid DataHomeSource = %q, want backend", reloaded.DataHomeSource)
	}
}
