package platform

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// DefaultTimezone is the owner's zone when server.toml names none.
const DefaultTimezone = "America/Montevideo"

// ConfigError is a setting that makes no sense.
type ConfigError struct{ Reason string }

func (e *ConfigError) Error() string { return "server.toml: " + e.Reason }

func configError(format string, args ...any) error { return &ConfigError{fmt.Sprintf(format, args...)} }

// ServerConfig is server.toml.
type ServerConfig struct {
	Owner     OwnerConfig        `toml:"owner"`
	Digest    DigestConfig       `toml:"digest"`
	Hot       HotConfig          `toml:"hot"`
	Relevance RelevanceConfig    `toml:"relevance"`
	GPU       GPUConfig          `toml:"gpu"`
	Linker    LinkerConfig       `toml:"linker"`
	Search    SearchConfig       `toml:"search"`
	Agent     AgentConfig        `toml:"agent"`
	MCP       MCPConfig          `toml:"mcp"`
	Schedules []ScheduleOverride `toml:"schedules"`
	Backup    BackupConfig       `toml:"backup"`
	Retention RetentionConfig    `toml:"retention"`
	Secrets   SecretsConfig      `toml:"secrets"`
	Storage   StorageConfig      `toml:"storage"`
	Spending  SpendingConfig     `toml:"spending"`
	Logging   LoggingConfig      `toml:"logging"`
}

// OwnerConfig is [owner].
type OwnerConfig struct {
	TelegramIDs []int64 `toml:"telegram_ids"`
	Timezone    string  `toml:"timezone"`
}

// DigestConfig is [digest].
type DigestConfig struct {
	// Mode is `manual` or `auto`.
	Mode                  string           `toml:"mode"`
	AutoPublishAfterHours uint32           `toml:"auto_publish_after_hours"`
	DefaultTarget         string           `toml:"default_target"`
	TopN                  int              `toml:"top_n"`
	MaxPerChat            int              `toml:"max_per_chat"`
	CentralMessages       int              `toml:"central_messages"`
	MMRLambda             float32          `toml:"mmr_lambda"`
	Schedule              []DigestSchedule `toml:"-"`
	RawSchedule           []toml.Primitive `toml:"schedule"`
}

// DigestSchedule is one [[digest.schedule]].
type DigestSchedule struct {
	Name       string   `toml:"name"`
	Cron       string   `toml:"cron"`
	PeriodDays uint32   `toml:"period_days"`
	ChatsTags  []string `toml:"chats_tags"`
	Target     string   `toml:"target"`
	Enabled    bool     `toml:"enabled"`
}

func defaultSchedule() DigestSchedule {
	return DigestSchedule{Name: "weekly", Cron: "0 0 10 * * Sun", PeriodDays: 7, Enabled: true}
}

// HotConfig is [hot].
type HotConfig struct {
	Weights    HotWeights   `toml:"weights"`
	Penalties  HotPenalties `toml:"penalties"`
	TrendWeeks uint32       `toml:"trend_weeks"`
}

// HotWeights is [hot.weights].
type HotWeights struct {
	Msgs      float64 `toml:"msgs"`
	Authors   float64 `toml:"authors"`
	Replies   float64 `toml:"replies"`
	Views     float64 `toml:"views"`
	Forwards  float64 `toml:"forwards"`
	Reactions float64 `toml:"reactions"`
	Spread    float64 `toml:"spread"`
	Trend     float64 `toml:"trend"`
	Relevance float64 `toml:"relevance"`
}

// HotPenalties is [hot.penalties].
type HotPenalties struct {
	Spam         float64 `toml:"spam"`
	Service      float64 `toml:"service"`
	StickersOnly float64 `toml:"stickers_only"`
}

// RelevanceConfig is [relevance].
type RelevanceConfig struct {
	Threshold float32 `toml:"threshold"`
}

// GPUConfig is [gpu].
type GPUConfig struct {
	NightWindow            string `toml:"night_window"`
	VoiceMaxMinutesDaytime uint32 `toml:"voice_max_minutes_daytime"`
}

// LinkerConfig is [linker].
type LinkerConfig struct {
	TimeoutS             uint64  `toml:"timeout_s"`
	MaxBytes             uint64  `toml:"max_bytes"`
	MaxRedirects         uint32  `toml:"max_redirects"`
	PerDomainIntervalS   float64 `toml:"per_domain_interval_s"`
	MaxTextChars         int     `toml:"max_text_chars"`
	JSFallbackBelowChars int     `toml:"js_fallback_below_chars"`
	YoutubeAudio         bool    `toml:"youtube_audio"`
}

// SearchConfig is [search].
type SearchConfig struct {
	RRFK              float64 `toml:"rrf_k"`
	MaxResults        int     `toml:"max_results"`
	MaxCharsPerResult int     `toml:"max_chars_per_result"`
	CacheSeconds      uint64  `toml:"cache_seconds"`
}

// AgentConfig is [agent].
type AgentConfig struct {
	MaxRounds             uint32  `toml:"max_rounds"`
	AnswerTimeoutS        uint64  `toml:"answer_timeout_s"`
	ToolOutputTokenBudget int     `toml:"tool_output_token_budget"`
	AnswerCacheSimilarity float32 `toml:"answer_cache_similarity"`
	AnswerCacheHours      uint32  `toml:"answer_cache_hours"`
}

// MCPConfig is [mcp].
type MCPConfig struct {
	AllowedHosts   []string `toml:"allowed_hosts"`
	AllowedOrigins []string `toml:"allowed_origins"`
}

// ScheduleOverride is one [[schedules]].
type ScheduleOverride struct {
	Name    string  `toml:"name"`
	Cron    *string `toml:"cron"`
	Enabled *bool   `toml:"enabled"`
}

// DefaultServerConfig is what an absent file means.
func DefaultServerConfig() ServerConfig {
	return ServerConfig{
		Owner: OwnerConfig{Timezone: DefaultTimezone},
		Digest: DigestConfig{
			Mode: "manual", AutoPublishAfterHours: 6, TopN: 7, MaxPerChat: 3,
			CentralMessages: 20, MMRLambda: 0.7, Schedule: []DigestSchedule{defaultSchedule()},
		},
		Hot: HotConfig{
			Weights: HotWeights{
				Msgs: 1, Authors: 1.5, Replies: 1, Views: 0.5, Forwards: 0.5, Reactions: 0.5,
				Spread: 1, Trend: 1, Relevance: 2,
			},
			Penalties:  HotPenalties{Spam: 3, Service: 5, StickersOnly: 5},
			TrendWeeks: 8,
		},
		Relevance: RelevanceConfig{Threshold: 0.45},
		GPU:       GPUConfig{NightWindow: "01:00-07:00", VoiceMaxMinutesDaytime: 20},
		Linker: LinkerConfig{
			TimeoutS: 15, MaxBytes: 5_000_000, MaxRedirects: 5, PerDomainIntervalS: 2,
			MaxTextChars: 20_000, JSFallbackBelowChars: 300,
		},
		Search: SearchConfig{RRFK: 60, MaxResults: 50, MaxCharsPerResult: 1500, CacheSeconds: 60},
		Agent: AgentConfig{
			MaxRounds: 8, AnswerTimeoutS: 60, ToolOutputTokenBudget: 6000,
			AnswerCacheSimilarity: 0.92, AnswerCacheHours: 24,
		},
		MCP:       MCPConfig{AllowedHosts: []string{"localhost", "127.0.0.1", "::1", "agent"}},
		Backup:    BackupConfig{MaxVolumeBytes: maxVolumeBytes, Keep: 14},
		Retention: RetentionConfig{LinkPagesDays: DefaultLinkPagesDays},
		Secrets:   SecretsConfig{WarnDays: DefaultWarnDays},
		Storage:   StorageConfig{WarnFreePercent: 10, CriticalFreePercent: 5},
		Spending: SpendingConfig{
			WarnPercent: DefaultWarnPercent, ExhaustedAfterFallbacks: DefaultExhaustedAfterFallbacks,
			DayZone: DayZoneUTC,
		},
		Logging: DefaultLogging(),
	}
}

// LoadServerConfig reads and checks server.toml.
func LoadServerConfig(path string) (ServerConfig, error) {
	config := DefaultServerConfig()
	text, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return config, nil
	}
	if err != nil {
		return config, fmt.Errorf("read %s: %w", path, err)
	}
	meta, err := toml.Decode(string(text), &config)
	if err != nil {
		return config, configError("%s: %v", path, err)
	}
	if meta.IsDefined("digest", "schedule") {
		config.Digest.Schedule = nil
		for _, raw := range config.Digest.RawSchedule {
			schedule := defaultSchedule()
			if err := meta.PrimitiveDecode(raw, &schedule); err != nil {
				return config, configError("digest.schedule: %v", err)
			}
			config.Digest.Schedule = append(config.Digest.Schedule, schedule)
		}
	}
	config.Digest.RawSchedule = nil

	return config, config.validate()
}

func (c *ServerConfig) validate() error {
	if _, err := time.LoadLocation(c.Owner.Timezone); err != nil {
		return configError("owner.timezone `%s` is not an IANA zone", c.Owner.Timezone)
	}
	if !slices.ContainsFunc(c.MCP.AllowedHosts, func(host string) bool { return strings.TrimSpace(host) != "" }) {
		return configError("mcp.allowed_hosts must name at least one host")
	}
	if c.Digest.Mode != "manual" && c.Digest.Mode != "auto" {
		return configError("digest.mode must be manual or auto")
	}
	if c.Relevance.Threshold < 0 || c.Relevance.Threshold > 1 {
		return configError("relevance.threshold must be between 0 and 1")
	}
	if c.Digest.TopN <= 0 || c.Digest.MaxPerChat <= 0 {
		return configError("digest.top_n and digest.max_per_chat must be at least 1")
	}

	return errors.Join(
		c.Storage.validate(), c.Spending.validate(), c.Retention.validate(),
		c.Secrets.validate(), c.Backup.validate(),
	)
}

// Timezone is the owner's zone.
func (c *ServerConfig) Timezone() *time.Location { return loadZone(c.Owner.Timezone) }

// SpendingZone is the zone the spending day is counted in.
func (c *ServerConfig) SpendingZone() *time.Location { return c.Spending.Zone(c.Timezone()) }

// BackupsKept is how many backups stay.
func (c *ServerConfig) BackupsKept() int {
	if c.Retention.Backups != nil {
		return *c.Retention.Backups
	}

	return c.Backup.Keep
}

// LogArchivesKept is how many log archives stay.
func (c *ServerConfig) LogArchivesKept() int {
	if c.Retention.LogArchives != nil {
		return *c.Retention.LogArchives
	}

	return c.Backup.KeepLogs
}

// IsOwner says whether the Telegram user owns the server.
func (c *ServerConfig) IsOwner(telegramID int64) bool {
	return slices.Contains(c.Owner.TelegramIDs, telegramID)
}

func loadZone(name string) *time.Location {
	zone, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}

	return zone
}
