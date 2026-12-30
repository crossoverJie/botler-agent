package desktopclient

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/crossoverJie/botler-agent/internal/config"
)

// Desktop roles describe what this app is in the deployment:
// it runs the backend helper itself, connects to a backend on the same
// computer (Docker or CLI), or is a pure remote client over Tailscale.
const (
	RoleServerApp   = "server-app"
	RoleServerLocal = "server-local"
	RoleClient      = "client"
)

// Data home sources for the desktop Data page: the connected backend's
// BOTLER_HOME_DIR, or this computer's local BOTLER_HOME_DIR.
const (
	DataHomeBackend = "backend"
	DataHomeLocal   = "local"
)

// NormalizeDataHomeSource maps unknown sources to the default backend.
func NormalizeDataHomeSource(value string) string {
	if strings.TrimSpace(value) == DataHomeLocal {
		return DataHomeLocal
	}
	return DataHomeBackend
}

// AvatarKind selects which picture the desktop app shows as the user's
// avatar: a bundled icon preset ("preset") or an uploaded picture
// ("image"). Empty is the default channel glyph.
const (
	AvatarKindPreset = "preset"
	AvatarKindImage  = "image"
)

// MaxDisplayNameRunes bounds the user's display name, long enough for a
// full name and short enough for the chat header.
const MaxDisplayNameRunes = 40

// Profile is the non-secret local configuration of one desktop client.
type Profile struct {
	// Appearance is the desktop appearance preference: "system" (default),
	// "light" or "dark".
	Appearance string `json:"appearance,omitempty"`
	// ShowStatusBar shows the quiet bottom status strip on the main window.
	ShowStatusBar bool `json:"show_status_bar,omitempty"`
	// DisplayName names the user on their own messages in the desktop
	// chat; empty keeps the channel name.
	DisplayName string `json:"display_name,omitempty"`
	// AvatarKind is "", "preset" or "image"; AvatarPreset names a bundled
	// icon when AvatarKind is "preset". Uploaded images live at
	// AvatarImagePath, never at a path stored here.
	AvatarKind         string `json:"avatar_kind,omitempty"`
	AvatarPreset       string `json:"avatar_preset,omitempty"`
	Role               string `json:"role"`
	ExposeViaTailscale bool   `json:"expose_via_tailscale"`
	RuntimeFile        string `json:"runtime_file"`
	RemoteEndpoint     string `json:"remote_endpoint"`
	TailscaleNode      string `json:"tailscale_node"`
	TailscaleClient    string `json:"tailscale_client"`
	TailscaleOwner     string `json:"tailscale_owner"`
	HelperBinary       string `json:"helper_binary"`
	DataRoot           string `json:"data_root"`
	ConfigDir          string `json:"config_dir"`
	BotlerHomeDir      string `json:"botler_home_dir"`
	// DataHomeSource picks where the Data page reads its projects.json:
	// "backend" (default) or "local".
	DataHomeSource string `json:"data_home_source,omitempty"`
	// HiddenAgents are the built-in local agents the user hid from the Run
	// Agent chooser. Empty shows every installed agent.
	HiddenAgents     []string `json:"hidden_agents,omitempty"`
	OpenAtLogin      bool     `json:"open_at_login"`
	SidebarCollapsed bool     `json:"sidebar_collapsed"`
	WindowWidth      int      `json:"window_width"`
	WindowHeight     int      `json:"window_height"`
}

// DesktopConfigDir is the client-only configuration directory.
func DesktopConfigDir() string {
	if value := strings.TrimSpace(os.Getenv("BOTLER_DESKTOP_CONFIG_DIR")); value != "" {
		return value
	}
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		if home, homeErr := os.UserHomeDir(); homeErr == nil {
			base = filepath.Join(home, ".config")
		}
	}
	return filepath.Join(base, "botler-desktop")
}

// ProfilePath is the persisted profile location.
func ProfilePath() string { return filepath.Join(DesktopConfigDir(), "config.json") }

// CachePath is the persisted 200-message offline cache location.
func CachePath() string { return filepath.Join(DesktopConfigDir(), "cache.json") }

// QuickMessagesPath is where the desktop's quick chat phrases are kept.
func QuickMessagesPath() string { return filepath.Join(DesktopConfigDir(), "quick-messages.json") }

// AvatarImagePath is where an uploaded avatar is kept, copied and
// normalized on upload so the original file can move or disappear.
func AvatarImagePath() string { return filepath.Join(DesktopConfigDir(), "avatar.png") }

// NormalizeDisplayName cleans a display name: line breaks and tabs become
// spaces, control characters are dropped, runs of whitespace collapse and
// the result is capped at MaxDisplayNameRunes.
func NormalizeDisplayName(value string) string {
	var b strings.Builder
	for _, r := range value {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			b.WriteRune(' ')
		case unicode.IsControl(r):
		default:
			b.WriteRune(r)
		}
	}
	name := strings.Join(strings.Fields(b.String()), " ")
	if runes := []rune(name); len(runes) > MaxDisplayNameRunes {
		name = strings.TrimSpace(string(runes[:MaxDisplayNameRunes]))
	}
	return name
}

func homeDir() string {
	home, _ := os.UserHomeDir()
	return home
}

// ExpandPath expands a leading ~ or ~/ using the current user's home directory.
func ExpandPath(value string) string {
	value = strings.TrimSpace(value)
	if value == "~" {
		return homeDir()
	}
	if strings.HasPrefix(value, "~/") {
		return filepath.Join(homeDir(), value[2:])
	}
	return value
}

// DefaultProfile resolves initial path defaults from the environment.
func DefaultProfile() Profile {
	configDir := strings.TrimSpace(os.Getenv("BOTLER_CONFIG_DIR"))
	if configDir == "" {
		configDir = filepath.Join(homeDir(), ".botler-agent")
	}
	home := strings.TrimSpace(os.Getenv("BOTLER_HOME_DIR"))
	if home == "" {
		home = filepath.Join(homeDir(), "botler-home")
	}
	return Profile{
		Appearance:      "system",
		Role:            RoleServerLocal,
		RuntimeFile:     filepath.Join(configDir, "desktop-runtime.json"),
		RemoteEndpoint:  "botler-me:8901",
		TailscaleNode:   "botler-me",
		TailscaleClient: "botler-desktop",
		DataRoot:        strings.TrimSpace(os.Getenv("DATA_ROOT")),
		ConfigDir:       configDir,
		BotlerHomeDir:   home,
		DataHomeSource:  DataHomeBackend,
		WindowWidth:     1180,
		WindowHeight:    780,
	}
}

// LoadProfile reads the client profile and fills missing fields from defaults.
func LoadProfile() (Profile, error) {
	profile := DefaultProfile()
	raw, err := os.ReadFile(ProfilePath())
	if err != nil {
		if os.IsNotExist(err) {
			return completeProfile(profile, DefaultProfile()), nil
		}
		return profile, err
	}
	if err := json.Unmarshal(raw, &profile); err != nil {
		return DefaultProfile(), err
	}
	return completeProfile(profile, DefaultProfile()), nil
}

func completeProfile(profile, defaults Profile) Profile {
	if profile.Appearance == "" {
		profile.Appearance = defaults.Appearance
	}
	profile.DisplayName = NormalizeDisplayName(profile.DisplayName)
	switch {
	case profile.AvatarKind == AvatarKindPreset && strings.TrimSpace(profile.AvatarPreset) != "":
		profile.AvatarPreset = strings.TrimSpace(profile.AvatarPreset)
	case profile.AvatarKind == AvatarKindImage:
		profile.AvatarPreset = ""
	default:
		profile.AvatarKind = ""
		profile.AvatarPreset = ""
	}
	if !validRole(profile.Role) {
		profile.Role = defaults.Role
	}
	if profile.RemoteEndpoint == "" {
		profile.RemoteEndpoint = defaults.RemoteEndpoint
	}
	if profile.TailscaleNode == "" {
		profile.TailscaleNode = defaults.TailscaleNode
	}
	if profile.TailscaleClient == "" {
		profile.TailscaleClient = defaults.TailscaleClient
	}
	if profile.DataRoot == "" {
		profile.DataRoot = defaults.DataRoot
	}
	if profile.ConfigDir == "" {
		profile.ConfigDir = defaults.ConfigDir
	}
	if profile.BotlerHomeDir == "" {
		profile.BotlerHomeDir = defaults.BotlerHomeDir
	}
	profile.DataHomeSource = NormalizeDataHomeSource(profile.DataHomeSource)
	if profile.WindowWidth <= 0 {
		profile.WindowWidth = defaults.WindowWidth
	}
	if profile.WindowHeight <= 0 {
		profile.WindowHeight = defaults.WindowHeight
	}
	profile.HelperBinary = ExpandPath(profile.HelperBinary)
	profile.ConfigDir = ExpandPath(profile.ConfigDir)
	profile.RuntimeFile = filepath.Join(profile.ConfigDir, "desktop-runtime.json")
	profile.DataRoot = ExpandPath(profile.DataRoot)
	if profile.DataRoot == "" {
		profile.DataRoot = readDotEnvValue(filepath.Join(profile.ConfigDir, ".env"), "DATA_ROOT")
	}
	profile.BotlerHomeDir = ExpandPath(profile.BotlerHomeDir)
	return profile
}

func readDotEnvValue(path, key string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(name) != key {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 &&
			((value[0] == '"' && value[len(value)-1] == '"') ||
				(value[0] == '\'' && value[len(value)-1] == '\'')) {
			value = value[1 : len(value)-1]
		}
		return ExpandPath(value)
	}
	return ""
}

// SaveProfile atomically writes the client profile with owner-only permissions.
func SaveProfile(profile Profile) error {
	raw, err := json.MarshalIndent(profile, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return config.WriteFileAtomic(ProfilePath(), raw, 0o600)
}

// HelperEnv returns the environment for a locally managed backend helper.
func (p Profile) HelperEnv() []string {
	env := append([]string(nil), os.Environ()...)
	if strings.TrimSpace(p.ConfigDir) != "" {
		env = setEnv(env, "BOTLER_CONFIG_DIR", p.ConfigDir)
	} else {
		env = unsetEnv(env, "BOTLER_CONFIG_DIR")
	}
	if strings.TrimSpace(p.DataRoot) != "" {
		env = setEnv(env, "DATA_ROOT", p.DataRoot)
	} else {
		env = unsetEnv(env, "DATA_ROOT")
	}
	if strings.TrimSpace(p.BotlerHomeDir) != "" {
		env = setEnv(env, "BOTLER_HOME_DIR", p.BotlerHomeDir)
	} else {
		env = unsetEnv(env, "BOTLER_HOME_DIR")
	}
	if strings.TrimSpace(p.RuntimeFile) != "" {
		env = setEnv(env, "DESKTOP_API_RUNTIME_FILE", p.RuntimeFile)
	} else {
		env = unsetEnv(env, "DESKTOP_API_RUNTIME_FILE")
	}
	if p.Role == RoleServerApp && p.ExposeViaTailscale {
		env = setEnv(env, "DESKTOP_TSNET_ENABLED", "1")
		env = setEnv(env, "DESKTOP_TSNET_HOSTNAME", p.TailscaleNode)
		env = setEnv(env, "DESKTOP_TSNET_OWNER", p.TailscaleOwner)
	} else {
		env = setEnv(env, "DESKTOP_TSNET_ENABLED", "0")
	}
	return env
}

func setEnv(env []string, key, value string) []string {
	prefix := key + "="
	for i, item := range env {
		if strings.HasPrefix(item, prefix) {
			env[i] = prefix + value
			return env
		}
	}
	return append(env, prefix+value)
}

func unsetEnv(env []string, key string) []string {
	prefix := key + "="
	out := env[:0]
	for _, item := range env {
		if !strings.HasPrefix(item, prefix) {
			out = append(out, item)
		}
	}
	return out
}

func validRole(role string) bool {
	switch role {
	case RoleServerApp, RoleServerLocal, RoleClient:
		return true
	default:
		return false
	}
}

// ValidateRemoteEndpoint enforces the design rule that remote connections use a MagicDNS
// hostname and port, never an arbitrary URL or raw IP:port.
func ValidateRemoteEndpoint(endpoint string) error {
	endpoint = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(endpoint), "botler://"))
	if endpoint == "" {
		return os.ErrInvalid
	}
	if strings.Contains(endpoint, "://") || strings.ContainsAny(endpoint, "/\\") {
		return os.ErrInvalid
	}
	host, port, err := splitHostPort(endpoint)
	if err != nil || host == "" || strings.EqualFold(host, "localhost") || isIP(host) {
		return os.ErrInvalid
	}
	if port <= 0 || port > 65535 {
		return os.ErrInvalid
	}
	return nil
}

// isIP reports whether value looks like a raw IPv4 or IPv6 address. It is a
// rejection heuristic for ValidateRemoteEndpoint, not a parser: anything that
// resembles an IP literal (including all-numeric dotted quads that fail strict
// parsing) must be rejected so remote endpoints stay MagicDNS hostnames.
func isIP(value string) bool {
	if strings.Contains(value, ":") {
		return true
	}
	parts := strings.Split(value, ".")
	if len(parts) != 4 {
		return false
	}
	for _, part := range parts {
		if part == "" || len(part) > 3 {
			return false
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	return true
}

// splitHostPort splits a MagicDNS host[:port] endpoint, defaulting the port to
// 8901 when omitted. The caller validates the resulting port range.
func splitHostPort(value string) (string, int, error) {
	host, rawPort, ok := strings.Cut(value, ":")
	if !ok {
		return value, 8901, nil
	}
	if rawPort == "" {
		return "", 0, os.ErrInvalid
	}
	for _, r := range rawPort {
		if r < '0' || r > '9' {
			return "", 0, os.ErrInvalid
		}
	}
	port, err := strconv.Atoi(rawPort)
	if err != nil {
		return "", 0, os.ErrInvalid
	}
	return host, port, nil
}

// ClientNodeStateDir is the persistent tsnet state directory for this desktop client.
func ClientNodeStateDir() string {
	return filepath.Join(DesktopConfigDir(), "tsnet-client")
}
