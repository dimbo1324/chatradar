package platform

import (
	"maps"
	"slices"
	"strings"
	"time"
)

// Defaults and limits of the newer sections of server.toml.
const (
	DefaultLinkPagesDays           = 30
	DefaultWarnDays                = 14
	DefaultWarnPercent             = 80
	DefaultExhaustedAfterFallbacks = 2
	DayZoneUTC                     = "utc"
	DayZoneOwner                   = "owner"

	minVolumeBytes     = 1_000_000
	maxVolumeBytes     = 4_000_000_000
	maxRetentionDays   = 36_500
	maxWarnDays        = 365
	maxWarnFreePercent = 50.0
)

// The secrets whose expiry the owner may write down.
var expiringSecrets = []string{
	"bot_token", "telegram_session", "gemini_api_key", "groq_api_key",
	"openrouter_api_key", "mistral_api_key",
}

// The model aliases, and which of them are local; privacy.ModelAlias is the typed form.
var modelAliases = map[string]bool{"local-small": true, "smart-local": true, "smart": false, "small": false}

// BackupConfig is [backup].
type BackupConfig struct {
	MaxVolumeBytes uint64 `toml:"max_volume_bytes"`
	Keep           int    `toml:"keep"`
	KeepLogs       int    `toml:"keep_logs"`
}

func (c BackupConfig) validate() error {
	if c.MaxVolumeBytes < minVolumeBytes || c.MaxVolumeBytes > maxVolumeBytes {
		return configError("backup.max_volume_bytes must be between %d and %d", minVolumeBytes, int64(maxVolumeBytes))
	}
	if c.Keep <= 0 {
		return configError("backup.keep must be at least 1")
	}

	return nil
}

// RetentionConfig is [retention]; a number of days 0 means "for ever".
type RetentionConfig struct {
	Backups         *int   `toml:"backups"`
	LogArchives     *int   `toml:"log_archives"`
	LinkPagesDays   uint32 `toml:"link_pages_days"`
	TranscriptsDays uint32 `toml:"transcripts_days"`
	FiguresDays     uint32 `toml:"figures_days"`
	ReportsDays     uint32 `toml:"reports_days"`
	SpendingDays    uint32 `toml:"spending_days"`
}

func (c RetentionConfig) validate() error {
	if c.Backups != nil && *c.Backups == 0 {
		return configError("retention.backups must be at least 1")
	}
	for name, days := range map[string]uint32{
		"link_pages_days": c.LinkPagesDays, "transcripts_days": c.TranscriptsDays,
		"figures_days": c.FiguresDays, "reports_days": c.ReportsDays, "spending_days": c.SpendingDays,
	} {
		if days > maxRetentionDays {
			return configError("retention.%s must be at most %d", name, maxRetentionDays)
		}
	}
	if c.LinkPagesDays == 0 {
		return configError("retention.link_pages_days must be at least 1")
	}

	return nil
}

// SecretsConfig is [secrets].
type SecretsConfig struct {
	WarnDays uint32            `toml:"warn_days"`
	Expires  map[string]string `toml:"expires"`
}

func (c SecretsConfig) validate() error {
	if c.WarnDays < 1 || c.WarnDays > maxWarnDays {
		return configError("secrets.warn_days must be between 1 and %d", maxWarnDays)
	}
	for _, name := range slices.Sorted(maps.Keys(c.Expires)) {
		if !slices.Contains(expiringSecrets, name) {
			return configError("secrets.expires names `%s`, which is not one of: %s",
				name, strings.Join(expiringSecrets, ", "))
		}
		if _, err := time.Parse(time.DateOnly, c.Expires[name]); err != nil {
			return configError("secrets.expires.%s is not a date (YYYY-MM-DD)", name)
		}
	}

	return nil
}

// Expiries is the dates by secret name.
func (c SecretsConfig) Expiries() map[string]time.Time {
	expiries := map[string]time.Time{}
	for name, text := range c.Expires {
		if date, err := time.Parse(time.DateOnly, text); err == nil {
			expiries[name] = date
		}
	}

	return expiries
}

// StorageConfig is [storage].
type StorageConfig struct {
	WarnFreePercent     float64 `toml:"warn_free_percent"`
	CriticalFreePercent float64 `toml:"critical_free_percent"`
}

func (c StorageConfig) validate() error {
	if !(c.CriticalFreePercent > 0 && c.CriticalFreePercent < c.WarnFreePercent &&
		c.WarnFreePercent <= maxWarnFreePercent) {
		return configError("storage: 0 < critical_free_percent < warn_free_percent <= %v must hold", maxWarnFreePercent)
	}

	return nil
}

// SpendingConfig is [spending].
type SpendingConfig struct {
	PaidAliases             []string          `toml:"paid_aliases"`
	DailyTokens             uint64            `toml:"daily_tokens"`
	Limits                  map[string]uint64 `toml:"limits"`
	WarnPercent             uint8             `toml:"warn_percent"`
	ExhaustedAfterFallbacks uint32            `toml:"exhausted_after_fallbacks"`
	DayZone                 string            `toml:"day_zone"`
}

// IsPaid says the alias costs money.
func (c SpendingConfig) IsPaid(alias string) bool { return slices.Contains(c.PaidAliases, alias) }

// LimitFor is the daily token limit of an alias; ok is false when it has none.
func (c SpendingConfig) LimitFor(alias string) (limit uint64, ok bool) {
	if !c.IsPaid(alias) {
		return 0, false
	}
	limit, set := c.Limits[alias]
	if !set {
		limit = c.DailyTokens
	}

	return limit, limit > 0
}

// WarnAt is the use at which the owner is warned.
func (c SpendingConfig) WarnAt(limit uint64) uint64 {
	percent := uint64(c.WarnPercent)

	return limit/100*percent + limit%100*percent/100
}

// Zone is the zone the spending day is counted in.
func (c SpendingConfig) Zone(ownerZone *time.Location) *time.Location {
	switch c.DayZone {
	case DayZoneUTC:
		return time.UTC
	case DayZoneOwner:
		return ownerZone
	default:
		return loadZone(c.DayZone)
	}
}

func (c SpendingConfig) validate() error {
	limited := slices.Sorted(maps.Keys(c.Limits))
	for _, alias := range slices.Concat(c.PaidAliases, limited) {
		local, known := modelAliases[alias]
		if !known {
			return configError("spending: `%s` is not a model alias", alias)
		}
		if local {
			return configError("spending: `%s` is local and is never limited", alias)
		}
	}
	for _, alias := range limited {
		if !c.IsPaid(alias) {
			return configError("spending: a limit is set for `%s`, which is not in paid_aliases", alias)
		}
	}
	if c.WarnPercent < 1 || c.WarnPercent > 99 {
		return configError("spending.warn_percent must be between 1 and 99")
	}
	if c.ExhaustedAfterFallbacks == 0 {
		return configError("spending.exhausted_after_fallbacks must be at least 1")
	}
	if c.DayZone != DayZoneUTC && c.DayZone != DayZoneOwner {
		if _, err := time.LoadLocation(c.DayZone); err != nil {
			return configError("spending.day_zone `%s` is not `utc`, `owner` or an IANA zone", c.DayZone)
		}
	}

	return nil
}
