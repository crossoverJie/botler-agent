// Package config loads the two-level .env configuration, providers.json and every env key
// the framework understands. It mirrors v1's src/config.ts (see docs/design/go-rewrite-adk-go.md
// §2.1) so an existing ~/.botler-agent keeps working byte-for-byte.
package config

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ModelMeta describes one model of a custom provider (providers.json).
type ModelMeta struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Reasoning     bool   `json:"reasoning"`
	ContextWindow int    `json:"contextWindow"`
	MaxTokens     int    `json:"maxTokens"`
	// Vision reports whether the model accepts image input. A missing value means "supported"
	// (v1 treats an absent field as text+image); only an explicit false turns images off.
	Vision *bool `json:"vision,omitempty"`
}

// VisionEnabled reports whether this model accepts image input.
func (m ModelMeta) VisionEnabled() bool { return m.Vision == nil || *m.Vision }

// Wire protocols a custom provider may speak.
const (
	APIOpenAICompletions = "openai-completions"
	APIAnthropicMessages = "anthropic-messages"
)

// RetryNotifyMode controls how much of the LLM retry / fallback process is announced to
// interactive chat channels.
type RetryNotifyMode string

// Supported LLM_RETRY_NOTIFY values.
const (
	RetryNotifyOff      RetryNotifyMode = "off"      // stderr only
	RetryNotifyFallback RetryNotifyMode = "fallback" // default: announce provider switches only
	RetryNotifyAll      RetryNotifyMode = "all"      // also announce the first retry per provider
)

// ProviderTarget is one fully-resolved (provider, model) pair in the fallback chain.
type ProviderTarget struct {
	Provider string
	Model    string
}

// CustomProvider is one entry of providers.json.
type CustomProvider struct {
	ID       string
	API      string
	BaseURL  string
	APIKey   string
	Models   []ModelMeta
	Priority *int
	Model    string
	Fallback *bool
}

// Config is the resolved runtime configuration.
type Config struct {
	DataRoot string
	Provider string
	Model    string

	CustomProviders []CustomProvider

	MaxRetries      int
	RetryBaseDelay  time.Duration
	RetryMaxDelay   time.Duration
	RetryBudget     time.Duration
	RequestTimeout  time.Duration
	FallbackEnabled bool
	RetryNotify     RetryNotifyMode

	TelegramToken     string
	TelegramAllowFrom string

	FeishuAppID             string
	FeishuAppSecret         string
	FeishuVerificationToken string
	FeishuEncryptKey        string
	FeishuPort              int
	FeishuAllowFrom         string

	WeChatEnabled                    bool
	WeChatAllowFrom                  string
	WeChatReminderHours              int
	WeChatImageBatchSeconds          int
	GitPush                          bool
	BotlerHomeDir                    string
	DesktopAPIEnabled                bool
	DesktopAPIHost                   string
	DesktopAPIPort                   int
	DesktopAPIAdvertisePort          int
	DesktopRuntimeFile               string
	DesktopTSNetEnabled              bool
	DesktopTSNetHostname             string
	DesktopTSNetStateDir             string
	DesktopTSNetAuthKey              string
	DesktopTSNetOwner                string
	DesktopTSNetPort                 int
	WebUIEnabled                     bool
	WebUIPort                        int
	WebUIHost                        string
	SchedulerEnabled                 bool
	SchedulesFile                    string
	HolidaysFile                     string
	HolidayAPIURL                    string
	LogDir                           string
	MonitorEnabled                   bool
	MonitorPort                      int
	MaxToolTurns                     int
	ConversationContextOn            bool
	ConversationContextTurns         int
	ConversationTurnMaxChars         int
	ConversationContextMax           int
	ConversationDir                  string
	ConversationV2Dir                string
	ConversationArchiveEnabled       bool
	ConversationArchiveRetention     time.Duration
	ConversationArchiveSessionMax    int64
	ConversationArchiveTotalMax      int64
	ConversationArchiveSegmentMax    int64
	ConversationArchiveSegmentMaxAge time.Duration
	ConversationArchiveCleanupEvery  time.Duration
	ConversationSummaryEnabled       bool
	ConversationSummaryProvider      string
	ConversationSummaryModel         string
	ConversationSummaryTriggerTurns  int
	ConversationSummaryKeepTurns     int
	ConversationSummaryMaxChars      int
	ConversationSummaryInputMaxChars int
	ConversationSummaryTimeout       time.Duration
	ConversationSummaryRetryBackoff  time.Duration

	MemoryDir                 string
	MemoryInjectMaxChars      int
	MemoryPersonalMaxChars    int
	MemoryProjectMaxChars     int
	MemoryGlobalMaxChars      int
	MemoryRouteGlobalMaxChars int
	MemoryRecallMaxChars      int
	ProjectLessonsMaxChars    int
	MemoryPrincipalAliases    map[string]string
	MemoryStrictLog           bool
	MemoryProposalMaxPending  int
	MemoryProposalTTL         time.Duration
	MemoryProposalRetention   time.Duration

	MemoryReflectionEnabled         bool
	MemoryReflectionProvider        string
	MemoryReflectionModel           string
	MemoryReflectionTimeout         time.Duration
	MemoryReflectionMaxCandidates   int
	MemoryReflectionSessionCooldown time.Duration
	MemoryReflectionDailyBudget     int
	MemoryReflectionPeriodicEvery   int
	MemoryReflectionNotify          bool
	MemoryReflectionResultTTL       time.Duration
	MemoryReflectionResultCacheSize int

	HistorySearchEnabled    bool
	HistoryAutoRecall       bool
	HistoryIndexInterval    time.Duration
	HistoryMaxDBBytes       int64
	HistoryBoundedLikeLimit int
	HistoryRecallMaxResults int
	TaskLogRetention        time.Duration
}

var (
	current   *Config
	currentMu sync.Mutex
)

// C returns the process configuration (set by Load).
func C() *Config {
	currentMu.Lock()
	defer currentMu.Unlock()
	if current == nil {
		current = Load()
	}
	return current
}

// Set replaces the process configuration (tests only).
func Set(c *Config) {
	currentMu.Lock()
	current = c
	currentMu.Unlock()
}

// UserConfigDir is the externalized config directory: BOTLER_CONFIG_DIR, else ~/.botler-agent.
// It can only come from a real process env var (not from .env itself) to avoid a chicken-and-egg
// situation. The value is read on every call so an overriding process env var always wins.
func UserConfigDir() string {
	if v := os.Getenv("BOTLER_CONFIG_DIR"); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ".botler-agent"
	}
	return filepath.Join(home, ".botler-agent")
}

// ParseDotEnv loads key=value lines from path into the process environment. Values already set
// in the environment (including by a higher-priority .env) are never overwritten.
func ParseDotEnv(path string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		eq := strings.Index(trimmed, "=")
		if eq == -1 {
			continue
		}
		key := strings.TrimSpace(trimmed[:eq])
		value := strings.TrimSpace(trimmed[eq+1:])
		if len(value) >= 2 {
			if (value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'') {
				value = value[1 : len(value)-1]
			}
		}
		if key == "" {
			continue
		}
		if _, ok := os.LookupEnv(key); !ok {
			_ = os.Setenv(key, value)
		}
	}
}

// Load reads the user-level .env (only; v3 deliberately drops the source-dir fallback, see the
// design doc §2.1 Q-10) and resolves every configuration key.
func Load() *Config {
	ParseDotEnv(filepath.Join(UserConfigDir(), ".env"))
	c := &Config{
		DataRoot:                         os.Getenv("DATA_ROOT"),
		Provider:                         envOr("PI_PROVIDER", "anthropic"),
		Model:                            envOr("PI_MODEL", "claude-sonnet-4-5"),
		MaxRetries:                       envNonNegativeInt("LLM_MAX_RETRIES", 2),
		RetryBaseDelay:                   time.Duration(envPositiveInt("LLM_RETRY_BASE_MS", 1000)) * time.Millisecond,
		RetryMaxDelay:                    time.Duration(envPositiveInt("LLM_RETRY_MAX_MS", 15000)) * time.Millisecond,
		RetryBudget:                      time.Duration(envNonNegativeInt("LLM_RETRY_BUDGET_SECONDS", 0)) * time.Second,
		RequestTimeout:                   time.Duration(envNonNegativeInt("LLM_REQUEST_TIMEOUT_SECONDS", 0)) * time.Second,
		FallbackEnabled:                  os.Getenv("LLM_FALLBACK_ENABLED") != "0",
		RetryNotify:                      parseRetryNotify(os.Getenv("LLM_RETRY_NOTIFY")),
		TelegramToken:                    os.Getenv("TELEGRAM_BOT_TOKEN"),
		TelegramAllowFrom:                os.Getenv("TELEGRAM_ALLOW_FROM"),
		FeishuAppID:                      os.Getenv("FEISHU_APP_ID"),
		FeishuAppSecret:                  os.Getenv("FEISHU_APP_SECRET"),
		FeishuVerificationToken:          os.Getenv("FEISHU_VERIFICATION_TOKEN"),
		FeishuEncryptKey:                 os.Getenv("FEISHU_ENCRYPT_KEY"),
		FeishuPort:                       envInt("FEISHU_PORT", 3000),
		FeishuAllowFrom:                  os.Getenv("FEISHU_ALLOW_FROM"),
		WeChatEnabled:                    os.Getenv("WECHAT_ENABLED") == "1",
		WeChatAllowFrom:                  os.Getenv("WECHAT_ALLOW_FROM"),
		WeChatReminderHours:              parseWeChatReminderHours(),
		WeChatImageBatchSeconds:          parseWeChatImageBatchSeconds(),
		GitPush:                          os.Getenv("GIT_PUSH") == "1",
		BotlerHomeDir:                    envOr("BOTLER_HOME_DIR", defaultBotlerHomeDir()),
		DesktopAPIEnabled:                os.Getenv("DESKTOP_API_ENABLED") == "1",
		DesktopAPIHost:                   envOr("DESKTOP_API_HOST", "127.0.0.1"),
		DesktopAPIPort:                   envInt("DESKTOP_API_PORT", 0),
		DesktopAPIAdvertisePort:          envInt("DESKTOP_API_ADVERTISE_PORT", 0),
		DesktopRuntimeFile:               envOr("DESKTOP_API_RUNTIME_FILE", filepath.Join(UserConfigDir(), "desktop-runtime.json")),
		DesktopTSNetEnabled:              os.Getenv("DESKTOP_TSNET_ENABLED") == "1",
		DesktopTSNetHostname:             envOr("DESKTOP_TSNET_HOSTNAME", "botler-me"),
		DesktopTSNetStateDir:             envOr("DESKTOP_TSNET_STATE_DIR", filepath.Join(UserConfigDir(), "tsnet")),
		DesktopTSNetAuthKey:              os.Getenv("DESKTOP_TSNET_AUTH_KEY"),
		DesktopTSNetOwner:                os.Getenv("DESKTOP_TSNET_OWNER"),
		DesktopTSNetPort:                 envInt("DESKTOP_TSNET_PORT", 8901),
		WebUIEnabled:                     os.Getenv("WEBUI_ENABLED") == "1",
		WebUIPort:                        envInt("WEBUI_PORT", 8900),
		WebUIHost:                        envOr("WEBUI_HOST", "127.0.0.1"),
		SchedulerEnabled:                 os.Getenv("SCHEDULER_ENABLED") == "1",
		SchedulesFile:                    envOr("BOTLER_SCHEDULES_FILE", filepath.Join(UserConfigDir(), "schedules.json")),
		HolidaysFile:                     envOr("BOTLER_HOLIDAYS_FILE", filepath.Join(UserConfigDir(), "holidays.json")),
		HolidayAPIURL:                    envOr("BOTLER_HOLIDAY_API_URL", "https://raw.githubusercontent.com/NateScarlet/holiday-cn/master/{year}.json"),
		LogDir:                           envOr("BOTLER_LOG_DIR", filepath.Join(UserConfigDir(), "task-logs")),
		MonitorEnabled:                   os.Getenv("MONITOR_ENABLED") != "0",
		MonitorPort:                      parseMonitorPort(),
		MaxToolTurns:                     parseMaxToolTurns(),
		ConversationContextOn:            os.Getenv("CONVERSATION_CONTEXT_ENABLED") != "0",
		ConversationContextTurns:         parseConversationContextTurns(),
		ConversationTurnMaxChars:         parseConversationTurnMaxChars(),
		ConversationContextMax:           parseConversationContextMaxChars(),
		ConversationDir:                  filepath.Join(UserConfigDir(), "conversations"),
		ConversationV2Dir:                filepath.Join(UserConfigDir(), "conversations-v2"),
		ConversationArchiveEnabled:       os.Getenv("CONVERSATION_ARCHIVE_ENABLED") == "1",
		ConversationArchiveRetention:     envDurationOr("CONVERSATION_ARCHIVE_RETENTION", 720*time.Hour),
		ConversationArchiveSessionMax:    envPositiveInt64("CONVERSATION_ARCHIVE_SESSION_MAX_BYTES", 20<<20),
		ConversationArchiveTotalMax:      envPositiveInt64("CONVERSATION_ARCHIVE_TOTAL_MAX_BYTES", 200<<20),
		ConversationArchiveSegmentMax:    envPositiveInt64("CONVERSATION_ARCHIVE_SEGMENT_MAX_BYTES", 2<<20),
		ConversationArchiveSegmentMaxAge: envDurationOr("CONVERSATION_ARCHIVE_SEGMENT_MAX_AGE", 24*time.Hour),
		ConversationArchiveCleanupEvery:  envDurationOr("CONVERSATION_ARCHIVE_CLEANUP_INTERVAL", time.Hour),
		ConversationSummaryEnabled:       os.Getenv("CONVERSATION_SUMMARY_ENABLED") == "1",
		ConversationSummaryProvider:      os.Getenv("CONVERSATION_SUMMARY_PROVIDER"),
		ConversationSummaryModel:         os.Getenv("CONVERSATION_SUMMARY_MODEL"),
		ConversationSummaryTriggerTurns:  envPositiveInt("CONVERSATION_SUMMARY_TRIGGER_TURNS", 12),
		ConversationSummaryKeepTurns:     envNonNegativeInt("CONVERSATION_SUMMARY_KEEP_TURNS", 5),
		ConversationSummaryMaxChars:      envPositiveInt("CONVERSATION_SUMMARY_MAX_CHARS", 1200),
		ConversationSummaryInputMaxChars: envPositiveInt("CONVERSATION_SUMMARY_INPUT_MAX_CHARS", 8000),
		ConversationSummaryTimeout:       envDurationOr("CONVERSATION_SUMMARY_TIMEOUT", 30*time.Second),
		ConversationSummaryRetryBackoff:  envDurationOr("CONVERSATION_SUMMARY_RETRY_BACKOFF", 10*time.Minute),

		MemoryDir:                 envOr("MEMORY_DIR", filepath.Join(UserConfigDir(), "memory")),
		MemoryInjectMaxChars:      envPositiveInt("MEMORY_INJECT_MAX_CHARS", 1500),
		MemoryPersonalMaxChars:    envPositiveInt("MEMORY_PERSONAL_MAX_CHARS", 400),
		MemoryProjectMaxChars:     envPositiveInt("MEMORY_PROJECT_MAX_CHARS", 400),
		MemoryGlobalMaxChars:      envPositiveInt("MEMORY_GLOBAL_MAX_CHARS", 200),
		MemoryRouteGlobalMaxChars: envPositiveInt("MEMORY_ROUTE_GLOBAL_MAX_CHARS", 300),
		MemoryRecallMaxChars:      envPositiveInt("MEMORY_RECALL_MAX_CHARS", 500),
		ProjectLessonsMaxChars:    envPositiveInt("PROJECT_LESSONS_MAX_CHARS", 800),
		MemoryPrincipalAliases:    parsePrincipalAliases(os.Getenv("MEMORY_PRINCIPAL_ALIASES")),
		MemoryStrictLog:           os.Getenv("MEMORY_STRICT_LOG") == "1",
		MemoryProposalMaxPending:  envPositiveInt("MEMORY_PROPOSAL_MAX_PENDING", 100),
		MemoryProposalTTL:         envDurationOr("MEMORY_PROPOSAL_TTL", 336*time.Hour),
		MemoryProposalRetention:   envDurationOr("MEMORY_PROPOSAL_RETENTION", 720*time.Hour),

		MemoryReflectionEnabled:         os.Getenv("MEMORY_REFLECTION_ENABLED") == "1",
		MemoryReflectionProvider:        os.Getenv("MEMORY_REFLECTION_PROVIDER"),
		MemoryReflectionModel:           os.Getenv("MEMORY_REFLECTION_MODEL"),
		MemoryReflectionTimeout:         envDurationOr("MEMORY_REFLECTION_TIMEOUT", 20*time.Second),
		MemoryReflectionMaxCandidates:   envPositiveInt("MEMORY_REFLECTION_MAX_CANDIDATES", 3),
		MemoryReflectionSessionCooldown: envDurationOr("MEMORY_REFLECTION_SESSION_COOLDOWN", 10*time.Minute),
		MemoryReflectionDailyBudget:     envNonNegativeInt("MEMORY_REFLECTION_DAILY_BUDGET", 50),
		MemoryReflectionPeriodicEvery:   envNonNegativeInt("MEMORY_REFLECTION_PERIODIC_EVERY", 0),
		MemoryReflectionNotify:          os.Getenv("MEMORY_REFLECTION_NOTIFY") == "1",
		MemoryReflectionResultTTL:       envDurationOr("MEMORY_REFLECTION_RESULT_TTL", 10*time.Minute),
		MemoryReflectionResultCacheSize: envPositiveInt("MEMORY_REFLECTION_RESULT_CACHE_SIZE", 128),
		HistorySearchEnabled:            os.Getenv("HISTORY_SEARCH_ENABLED") == "1",
		HistoryAutoRecall:               os.Getenv("HISTORY_AUTO_RECALL") == "1",
		HistoryIndexInterval:            envDurationOr("HISTORY_INDEX_INTERVAL", 5*time.Minute),
		HistoryMaxDBBytes:               envPositiveInt64("HISTORY_MAX_DB_BYTES", 512<<20),
		HistoryBoundedLikeLimit:         envPositiveInt("HISTORY_BOUNDED_LIKE_LIMIT", 10_000),
		HistoryRecallMaxResults:         envPositiveInt("HISTORY_RECALL_MAX_RESULTS", 3),
		TaskLogRetention:                envDurationOr("TASK_LOG_RETENTION", 0),
	}
	if c.ConversationSummaryKeepTurns >= c.ConversationSummaryTriggerTurns {
		clamped := c.ConversationSummaryTriggerTurns - 1
		if clamped < 0 {
			clamped = 0
		}
		warnf("CONVERSATION_SUMMARY_KEEP_TURNS=%d must be less than CONVERSATION_SUMMARY_TRIGGER_TURNS=%d; using %d",
			c.ConversationSummaryKeepTurns, c.ConversationSummaryTriggerTurns, clamped)
		c.ConversationSummaryKeepTurns = clamped
	}
	c.CustomProviders = buildCustomProviders(c.Provider)
	return c
}

func envOr(key, def string) string {
	// v1 uses `process.env.X ?? default`: an explicitly empty value is a value, not "unset".
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
}

func defaultBotlerHomeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "botler-home")
}

func envInt(key string, def int) int {
	raw, ok := os.LookupEnv(key)
	if !ok || raw == "" {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return def
	}
	return n
}

// envNonNegativeInt returns def when key is unset, unparsable, or negative.
// Zero is preserved so keys such as LLM_MAX_RETRIES=0 can turn features off.
func envNonNegativeInt(key string, def int) int {
	n := envInt(key, def)
	if n < 0 {
		return def
	}
	return n
}

// envPositiveInt returns def when key is unset, unparsable, or <= 0 (used for backoff delays so
// LLM_RETRY_BASE_MS=0 cannot degrade into a zero-delay retry storm; use LLM_MAX_RETRIES=0 to disable).
func envPositiveInt(key string, def int) int {
	n := envInt(key, def)
	if n <= 0 {
		return def
	}
	return n
}

// envDurationOr returns def when key is unset, unparsable, or non-positive.
func envDurationOr(key string, def time.Duration) time.Duration {
	raw, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(raw) == "" {
		return def
	}
	d, err := time.ParseDuration(strings.TrimSpace(raw))
	if err != nil || d <= 0 {
		return def
	}
	return d
}

func envPositiveInt64(key string, def int64) int64 {
	raw, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(raw) == "" {
		return def
	}
	n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || n <= 0 {
		return def
	}
	return n
}

func parseRetryNotify(v string) RetryNotifyMode {
	switch RetryNotifyMode(strings.ToLower(strings.TrimSpace(v))) {
	case RetryNotifyOff:
		return RetryNotifyOff
	case RetryNotifyAll:
		return RetryNotifyAll
	case RetryNotifyFallback, "":
		return RetryNotifyFallback
	default:
		warnf("invalid LLM_RETRY_NOTIFY %q, falling back to %q", v, RetryNotifyFallback)
		return RetryNotifyFallback
	}
}

func parseMonitorPort() int {
	n := envInt("MONITOR_PORT", 8899)
	if n <= 0 {
		return 8899
	}
	return n
}

// parseNumber mirrors Number(value): a float, plus ok=false for NaN / non-numeric input.
func parseNumber(raw string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(f) {
		return 0, false
	}
	return f, true
}

// parseMaxToolTurns falls back to 20 for invalid values (non-integer / < 1).
func parseMaxToolTurns() int {
	f, ok := parseNumber(envOr("MAX_TOOL_TURNS", "20"))
	if !ok || f != math.Trunc(f) || f < 1 {
		return 20
	}
	return int(f)
}

// parseConversationContextTurns: 0 disables injection, invalid values fall back to 5.
func parseConversationContextTurns() int {
	f, ok := parseNumber(envOr("CONVERSATION_CONTEXT_TURNS", "5"))
	if !ok || f != math.Trunc(f) || f < 0 {
		return 5
	}
	return int(f)
}

func parseConversationTurnMaxChars() int {
	f, ok := parseNumber(envOr("CONVERSATION_TURN_MAX_CHARS", "4000"))
	if !ok || f < 1 {
		return 4000
	}
	return int(math.Floor(f))
}

func parseConversationContextMaxChars() int {
	f, ok := parseNumber(envOr("CONVERSATION_CONTEXT_MAX_CHARS", "12000"))
	if !ok || f < 1 {
		return 12000
	}
	return int(math.Floor(f))
}

// parsePrincipalAliases parses MEMORY_PRINCIPAL_ALIASES ("channel:principal=owner,...").
// Malformed entries are skipped.
func parsePrincipalAliases(raw string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		eq := strings.Index(part, "=")
		if eq <= 0 || eq == len(part)-1 {
			continue
		}
		key := strings.TrimSpace(part[:eq])
		val := strings.TrimSpace(part[eq+1:])
		if key == "" || val == "" || !strings.Contains(key, ":") {
			continue
		}
		out[key] = val
	}
	return out
}

// parseWeChatReminderHours: "0" disables reminders; 1-24 active (>24 clamps to 24);
// anything else falls back to the default 23.
func parseWeChatReminderHours() int {
	raw, ok := os.LookupEnv("WECHAT_REMINDER_HOURS")
	if ok && raw == "0" {
		return 0
	}
	if !ok || raw == "" {
		return 23
	}
	n, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 1 {
		return 23
	}
	if n > 24 {
		return 24
	}
	return int(n)
}

// parseWeChatImageBatchSeconds: "0" disables batching; a non-negative integer sets the window;
// anything invalid falls back to 60.
func parseWeChatImageBatchSeconds() int {
	raw, ok := os.LookupEnv("WECHAT_IMAGE_BATCH_SECONDS")
	if ok && raw == "0" {
		return 0
	}
	f, ok := parseNumber(envOr("WECHAT_IMAGE_BATCH_SECONDS", "60"))
	if !ok || f < 0 {
		return 60
	}
	return int(math.Floor(f))
}

// ParseProviderAPI normalizes a provider's `api` value; ok=false means unsupported (skip it).
func ParseProviderAPI(raw string) (api string, ok bool) {
	switch raw {
	case "", "openai", "openai-completions":
		return APIOpenAICompletions, true
	case "anthropic", "anthropic-messages":
		return APIAnthropicMessages, true
	}
	return "", false
}

// legacyCustomModels mirrors v1's built-in CUSTOM_MODELS list for the legacy CUSTOM_* env fallback.
var legacyCustomModels = []ModelMeta{
	{ID: "your-model-pro", Name: "Your Model Pro", Reasoning: true, ContextWindow: 1048576, MaxTokens: 393216},
	{ID: "your-model-flash", Name: "Your Model Flash", Reasoning: false, ContextWindow: 1048576, MaxTokens: 393216},
}

// LoadProvidersFile parses <UserConfigDir>/providers.json. Malformed entries are skipped with a
// warning; a missing / unusable file returns nil so the caller can fall back.
func LoadProvidersFile() []CustomProvider {
	file := filepath.Join(UserConfigDir(), "providers.json")
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var doc struct {
		Providers map[string]struct {
			API      any             `json:"api"`
			BaseURL  any             `json:"baseUrl"`
			APIKey   any             `json:"apiKey"`
			Models   json.RawMessage `json:"models"`
			Priority json.RawMessage `json:"priority"`
			Model    any             `json:"model"`
			Fallback json.RawMessage `json:"fallback"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		warnf("failed to parse %s, falling back to CUSTOM_* env config: %v", file, err)
		return nil
	}
	ids := make([]string, 0, len(doc.Providers))
	for id := range doc.Providers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var out []CustomProvider
	for _, id := range ids {
		p := doc.Providers[id]
		baseURL, _ := p.BaseURL.(string)
		apiKey, _ := p.APIKey.(string)
		if baseURL == "" || apiKey == "" {
			continue
		}
		rawAPI := ""
		if s, ok := p.API.(string); ok {
			rawAPI = s
		}
		api, ok := ParseProviderAPI(rawAPI)
		if !ok {
			warnf("skipping provider %q: unsupported api %q", id, rawAPI)
			continue
		}
		var models []ModelMeta
		if len(p.Models) > 0 {
			if err := json.Unmarshal(p.Models, &models); err != nil {
				continue
			}
		}
		kept := make([]ModelMeta, 0, len(models))
		for _, m := range models {
			if m.ID == "" {
				continue
			}
			if m.Name == "" {
				m.Name = m.ID
			}
			kept = append(kept, m)
		}
		if len(kept) == 0 {
			continue
		}
		var priority *int
		if rawPrio := strings.TrimSpace(string(p.Priority)); rawPrio != "" && rawPrio != "null" {
			var v int
			if err := json.Unmarshal(p.Priority, &v); err != nil {
				warnf("provider %q has invalid priority %s, ignoring priority", id, rawPrio)
			} else {
				priority = &v
			}
		}
		model, _ := p.Model.(string)
		model = strings.TrimSpace(model)
		var fallback *bool
		if rawFB := strings.TrimSpace(string(p.Fallback)); rawFB != "" && rawFB != "null" {
			var v bool
			if err := json.Unmarshal(p.Fallback, &v); err != nil {
				warnf("provider %q has invalid fallback %s, ignoring fallback", id, rawFB)
			} else {
				fallback = &v
			}
		}
		out = append(out, CustomProvider{
			ID:       id,
			API:      api,
			BaseURL:  baseURL,
			APIKey:   apiKey,
			Models:   kept,
			Priority: priority,
			Model:    model,
			Fallback: fallback,
		})
	}
	return out
}

// buildCustomProviders prefers providers.json; if it is missing/unusable, the legacy
// CUSTOM_BASE_URL / CUSTOM_API_KEY env vars apply — but only when PI_PROVIDER !== "anthropic"
// (the default), so a fresh install never reads CUSTOM_*.
func buildCustomProviders(provider string) []CustomProvider {
	if fromFile := LoadProvidersFile(); len(fromFile) > 0 {
		return fromFile
	}
	if provider == "anthropic" {
		return nil
	}
	baseURL := os.Getenv("CUSTOM_BASE_URL")
	apiKey := os.Getenv("CUSTOM_API_KEY")
	if baseURL == "" || apiKey == "" {
		return nil
	}
	id := provider
	if id == "" {
		id = "custom"
	}
	return []CustomProvider{{ID: id, API: APIOpenAICompletions, BaseURL: baseURL, APIKey: apiKey, Models: legacyCustomModels}}
}

// FindProvider returns the custom provider with the given id.
func (c *Config) FindProvider(id string) (CustomProvider, bool) {
	for _, p := range c.CustomProviders {
		if p.ID == id {
			return p, true
		}
	}
	return CustomProvider{}, false
}

// ProviderChain returns the ordered fallback chain. Element 0 is always the explicit choice
// (PI_PROVIDER / PI_MODEL); the rest are providers.json entries that opted in with `priority`.
func (c *Config) ProviderChain() []ProviderTarget {
	chain := []ProviderTarget{{Provider: c.Provider, Model: c.Model}}
	if !c.FallbackEnabled {
		return chain
	}
	var rest []CustomProvider
	for _, p := range c.CustomProviders {
		if p.ID == c.Provider || p.Priority == nil {
			continue
		}
		if p.Fallback != nil && !*p.Fallback {
			continue
		}
		if p.Model == "" {
			warnf("provider %q has priority but no model, skipping fallback", p.ID)
			continue
		}
		rest = append(rest, p)
	}
	sort.SliceStable(rest, func(i, j int) bool {
		if *rest[i].Priority != *rest[j].Priority {
			return *rest[i].Priority < *rest[j].Priority
		}
		return rest[i].ID < rest[j].ID
	})
	for _, p := range rest {
		chain = append(chain, ProviderTarget{Provider: p.ID, Model: p.Model})
	}
	return chain
}

func warnf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "[config] "+format+"\n", args...)
}
