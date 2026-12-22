package platform

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const secretsDir = "/run/secrets"

// Names of the secrets.
const (
	SecretPGPassword    = "pg_password"
	SecretNATSPassword  = "nats_password"
	SecretInternalToken = "internal_token"
	SecretMCPToken      = "mcp_token"
	SecretLiteLLMKey    = "litellm_key"
	SecretTGAPIID       = "tg_api_id"
	SecretTGAPIHash     = "tg_api_hash"
	SecretBotToken      = "bot_token"
)

// Secret is a value that never prints itself.
type Secret struct{ value string }

// NewSecret wraps a value.
func NewSecret(value string) Secret { return Secret{value} }

// Expose is the value, for the one place that sends it.
func (s Secret) Expose() string { return s.value }

// IsEmpty says whether there is no value.
func (s Secret) IsEmpty() bool { return s.value == "" }

func (Secret) String() string { return redacted }

// GoString keeps %#v from printing the value.
func (Secret) GoString() string { return "Secret(" + redacted + ")" }

// MarshalJSON keeps the value out of JSON.
func (Secret) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }

// ReadOptionalSecret looks in /run/secrets, then in <NAME>_FILE, then in <NAME>.
func ReadOptionalSecret(name string) (Secret, bool, error) {
	docker := filepath.Join(secretsDir, name)
	if info, err := os.Stat(docker); err == nil && info.Mode().IsRegular() {
		return readSecretFile(docker)
	}
	variable := secretEnvName(name)
	if path, ok := os.LookupEnv(variable + "_FILE"); ok {
		return readSecretFile(path)
	}
	if value := strings.TrimSpace(os.Getenv(variable)); value != "" {
		return NewSecret(value), true, nil
	}

	return Secret{}, false, nil
}

// ReadSecret is ReadOptionalSecret for a secret that must exist.
func ReadSecret(name string) (Secret, error) {
	secret, found, err := ReadOptionalSecret(name)
	if err == nil && !found {
		err = fmt.Errorf("secret %s is missing (set %s or %s_FILE): %w",
			name, secretEnvName(name), secretEnvName(name), fs.ErrNotExist)
	}

	return secret, err
}

func secretEnvName(name string) string {
	return strings.NewReplacer("-", "_", ".", "_").Replace(strings.ToUpper(name))
}

func readSecretFile(path string) (Secret, bool, error) {
	text, err := os.ReadFile(path)
	if err != nil {
		return Secret{}, false, fmt.Errorf("read %s: %w", path, err)
	}

	return NewSecret(strings.TrimSpace(string(text))), true, nil
}

// DataPaths are the folders of the data.
type DataPaths struct {
	Archive, Config, Exports, Backups, Models, Session string
}

// DataPathsFromEnv reads them from the environment.
func DataPathsFromEnv() DataPaths {
	return DataPaths{
		Archive: envOr("HOMEDECK_ARCHIVE_DIR", "/data/archive"),
		Config:  envOr("HOMEDECK_CONFIG_DIR", "/data/config"),
		Exports: envOr("HOMEDECK_EXPORTS_DIR", "/data/exports"),
		Backups: envOr("HOMEDECK_BACKUPS_DIR", "/data/backups"),
		Models:  envOr("HOMEDECK_MODELS_DIR", "/data/models"),
		Session: envOr("HOMEDECK_SESSION_DIR", "/data/session"),
	}
}

// ServerTOML is the settings file.
func (p DataPaths) ServerTOML() string { return filepath.Join(p.Config, "server.toml") }

// InterestsTOML is the owner's interests.
func (p DataPaths) InterestsTOML() string { return filepath.Join(p.Config, "interests.toml") }

// ChatsTOML is the library of chats.
func (p DataPaths) ChatsTOML() string { return filepath.Join(p.Config, "chats.toml") }

// TelegramJSON is the collector's settings.
func (p DataPaths) TelegramJSON() string { return filepath.Join(p.Config, "telegram.json") }

// DigestsDir is where digests are exported.
func (p DataPaths) DigestsDir() string { return filepath.Join(p.Exports, "digests") }

// ServiceEnv is what every service reads from its environment.
type ServiceEnv struct {
	Service                                            string
	Paths                                              DataPaths
	NATSURL, NATSUser                                  string
	NATSPassword                                       Secret
	HTTPAddr                                           string
	ControlAPIURL, AgentURL, LiteLLMURL, ValkeyURL     string
}

// ReadServiceEnv reads the environment of a service.
func ReadServiceEnv(service string) (ServiceEnv, error) {
	address := envOr("HOMEDECK_HTTP_ADDR", "0.0.0.0:8080")
	if _, _, err := net.SplitHostPort(address); err != nil {
		return ServiceEnv{}, fmt.Errorf("HOMEDECK_HTTP_ADDR: %w", err)
	}
	password, _, err := ReadOptionalSecret(SecretNATSPassword)
	if err != nil {
		return ServiceEnv{}, err
	}

	return ServiceEnv{
		Service:       service,
		Paths:         DataPathsFromEnv(),
		NATSURL:       envOr("NATS_URL", "nats://nats:4222"),
		NATSUser:      os.Getenv("NATS_USER"),
		NATSPassword:  password,
		HTTPAddr:      address,
		ControlAPIURL: envOr("CONTROL_API_URL", "http://control-api:8080"),
		AgentURL:      envOr("AGENT_URL", "http://agent:8080"),
		LiteLLMURL:    envOr("LITELLM_URL", "http://litellm:4000"),
		ValkeyURL:     envOr("VALKEY_URL", "redis://valkey:6379"),
	}, nil
}

// PostgresEnv is how to reach the database.
type PostgresEnv struct {
	Host, User, Database string
	Port                 uint16
	Password             Secret
	MaxConnections       uint32
}

// URL is the connection string.
func (p PostgresEnv) URL() Secret {
	address := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(p.User, p.Password.Expose()),
		Host:   net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port))),
		Path:   "/" + p.Database,
	}

	return NewSecret(address.String())
}

// ReadPostgresEnv reads the PG* variables.
func ReadPostgresEnv() (PostgresEnv, error) {
	port, portErr := strconv.ParseUint(envOr("PGPORT", "5432"), 10, 16)
	connections, connectionsErr := strconv.ParseUint(envOr("PG_MAX_CONNECTIONS", "8"), 10, 32)
	password, passwordErr := ReadSecret(SecretPGPassword)
	if err := errors.Join(portErr, connectionsErr, passwordErr); err != nil {
		return PostgresEnv{}, fmt.Errorf("postgres settings: %w", err)
	}

	return PostgresEnv{
		Host:           envOr("PGHOST", "postgres"),
		Port:           uint16(port),
		User:           envOr("PGUSER", "homedeck"),
		Database:       envOr("PGDATABASE", "homedeck"),
		Password:       password,
		MaxConnections: uint32(connections),
	}, nil
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); strings.TrimSpace(value) != "" {
		return value
	}

	return fallback
}
