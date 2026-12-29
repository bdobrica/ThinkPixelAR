// Package config loads and validates trusted operator configuration.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/bdobrica/ThinkPixelAR/internal/config/sessionruntimes"
)

const (
	maxConfigFileBytes    = 1 << 20
	maxDatabaseURLBytes   = 8 << 10
	maxListenAddressBytes = 255

	EnvConfigFile              = "THINKPIXELAR_CONFIG_FILE"
	EnvLocalSessionsFile       = "THINKPIXELAR_LOCAL_SESSIONS_FILE"
	EnvEnvironment             = "THINKPIXELAR_ENVIRONMENT"
	EnvListenAddress           = "THINKPIXELAR_HTTP_LISTEN_ADDRESS"
	EnvReadHeaderTimeout       = "THINKPIXELAR_HTTP_READ_HEADER_TIMEOUT"
	EnvReadTimeout             = "THINKPIXELAR_HTTP_READ_TIMEOUT"
	EnvWriteTimeout            = "THINKPIXELAR_HTTP_WRITE_TIMEOUT"
	EnvIdleTimeout             = "THINKPIXELAR_HTTP_IDLE_TIMEOUT"
	EnvShutdownTimeout         = "THINKPIXELAR_HTTP_SHUTDOWN_TIMEOUT"
	EnvStreamPollInterval      = "THINKPIXELAR_HTTP_STREAM_POLL_INTERVAL"
	EnvStreamHeartbeatInterval = "THINKPIXELAR_HTTP_STREAM_HEARTBEAT_INTERVAL"
	EnvStreamWriteTimeout      = "THINKPIXELAR_HTTP_STREAM_WRITE_TIMEOUT"
	EnvStreamQueryTimeout      = "THINKPIXELAR_HTTP_STREAM_QUERY_TIMEOUT"
	EnvStreamLifetime          = "THINKPIXELAR_HTTP_STREAM_LIFETIME"
	EnvDatabaseURL             = "THINKPIXELAR_DATABASE_URL"
	EnvDatabaseMaxOpenConns    = "THINKPIXELAR_DATABASE_MAX_OPEN_CONNS"
	EnvDatabaseMaxIdleConns    = "THINKPIXELAR_DATABASE_MAX_IDLE_CONNS"
)

// Environment selects validation rules appropriate to the deployment.
type Environment string

const (
	EnvironmentDevelopment Environment = "development"
	EnvironmentTest        Environment = "test"
	EnvironmentProduction  Environment = "production"
)

// Duration is a duration that is represented as a string in configuration files.
type Duration time.Duration

func (d Duration) Duration() time.Duration { return time.Duration(d) }

func (d *Duration) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return errors.New("duration must be a string")
	}
	parsed, err := time.ParseDuration(value)
	if err != nil {
		return errors.New("invalid duration")
	}
	*d = Duration(parsed)
	return nil
}

func (d Duration) MarshalJSON() ([]byte, error) {
	return json.Marshal(time.Duration(d).String())
}

// Secret is a configuration value that redacts itself from text and JSON output.
// Reveal must be used explicitly at the narrow boundary that consumes the secret.
type Secret struct{ value string }

func NewSecret(value string) Secret { return Secret{value: value} }
func (s Secret) Reveal() string     { return s.value }
func (s Secret) IsSet() bool        { return s.value != "" }
func (s Secret) String() string     { return redactedValue(s.value) }
func (s Secret) GoString() string   { return s.String() }
func (s Secret) MarshalText() ([]byte, error) {
	return []byte(s.String()), nil
}
func (s Secret) MarshalJSON() ([]byte, error) { return json.Marshal(s.String()) }

func (s *Secret) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return errors.New("secret must be a string")
	}
	s.value = value
	return nil
}

func redactedValue(value string) string {
	if value == "" {
		return ""
	}
	return "[REDACTED]"
}

// Config is the process-level configuration owned by ThinkPixelAR.
type Config struct {
	Environment    Environment                    `json:"environment"`
	Logging        LoggingConfig                  `json:"logging"`
	HTTP           HTTPConfig                     `json:"http"`
	Database       DatabaseConfig                 `json:"database"`
	Authentication AuthenticationConfig           `json:"authentication"`
	Kubernetes     *KubernetesConfig              `json:"kubernetes,omitempty"`
	LocalSessions  *sessionruntimes.LocalApproval `json:"local_sessions,omitempty"`
	Runtime        RuntimeSettings                `json:"runtime"`
}

type HTTPConfig struct {
	ListenAddress           string   `json:"listen_address"`
	ReadHeaderTimeout       Duration `json:"read_header_timeout"`
	ReadTimeout             Duration `json:"read_timeout"`
	WriteTimeout            Duration `json:"write_timeout"`
	IdleTimeout             Duration `json:"idle_timeout"`
	ShutdownTimeout         Duration `json:"shutdown_timeout"`
	StreamPollInterval      Duration `json:"stream_poll_interval"`
	StreamHeartbeatInterval Duration `json:"stream_heartbeat_interval"`
	StreamWriteTimeout      Duration `json:"stream_write_timeout"`
	StreamQueryTimeout      Duration `json:"stream_query_timeout"`
	StreamLifetime          Duration `json:"stream_lifetime"`
}

type DatabaseConfig struct {
	URL          Secret `json:"url"`
	MaxOpenConns int    `json:"max_open_conns"`
	MaxIdleConns int    `json:"max_idle_conns"`
}

// Default returns conservative local-development defaults. Production
// validation rejects the loopback listener and missing database URL.
func Default() Config {
	return Config{
		Environment:    EnvironmentDevelopment,
		Logging:        defaultLoggingConfig(),
		Authentication: AuthenticationConfig{Mode: AuthenticationDisabled},
		Runtime:        defaultRuntimeSettings(),
		Database: DatabaseConfig{
			MaxOpenConns: 8,
			MaxIdleConns: 4,
		},
		HTTP: HTTPConfig{
			ListenAddress:           "127.0.0.1:8080",
			ReadHeaderTimeout:       Duration(5 * time.Second),
			ReadTimeout:             Duration(30 * time.Second),
			WriteTimeout:            Duration(30 * time.Second),
			IdleTimeout:             Duration(2 * time.Minute),
			ShutdownTimeout:         Duration(30 * time.Second),
			StreamPollInterval:      Duration(time.Second),
			StreamHeartbeatInterval: Duration(15 * time.Second),
			StreamWriteTimeout:      Duration(5 * time.Second),
			StreamQueryTimeout:      Duration(5 * time.Second),
			StreamLifetime:          Duration(15 * time.Minute),
		},
	}
}

// Options supplies trusted I/O seams. Empty functions use the operating system.
type Options struct {
	FilePath  string
	LookupEnv func(string) (string, bool)
	ReadFile  func(string) ([]byte, error)
}

// Load applies defaults, then an optional JSON file, then environment overrides.
// A FilePath option takes precedence over THINKPIXELAR_CONFIG_FILE.
func Load(options Options) (Config, error) {
	lookupEnv := options.LookupEnv
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}
	readFile := options.ReadFile
	if readFile == nil {
		readFile = os.ReadFile
	}

	result := Default()
	path := options.FilePath
	if path == "" {
		path, _ = lookupEnv(EnvConfigFile)
	}
	if path != "" {
		if err := decodeStrictJSONFile(path, readFile, &result, "configuration file"); err != nil {
			return Config{}, err
		}
	}

	if err := applyEnvironment(&result, lookupEnv, readFile); err != nil {
		return Config{}, err
	}
	if err := result.Validate(); err != nil {
		return Config{}, fmt.Errorf("validate configuration: %w", err)
	}
	return result, nil
}

func decodeStrictJSONFile(path string, readFile func(string) ([]byte, error), target any, label string) error {
	data, err := readFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", label, err)
	}
	if len(data) > maxConfigFileBytes {
		return fmt.Errorf("%s exceeds 1 MiB", label)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("decode %s: %w", label, err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("decode %s: trailing data", label)
	}
	return nil
}

func applyEnvironment(config *Config, lookup func(string) (string, bool), readFile func(string) ([]byte, error)) error {
	stringValue(lookup, EnvEnvironment, func(value string) { config.Environment = Environment(value) })
	applyLoggingEnvironment(&config.Logging, lookup)
	stringValue(lookup, EnvListenAddress, func(value string) { config.HTTP.ListenAddress = value })
	stringValue(lookup, EnvDatabaseURL, func(value string) { config.Database.URL = NewSecret(value) })
	applyAuthenticationEnvironment(&config.Authentication, lookup)

	if value, ok := lookup(EnvDatabaseMaxOpenConns); ok {
		parsed, err := strconv.Atoi(value)
		if err != nil {
			return fmt.Errorf("parse %s: invalid integer", EnvDatabaseMaxOpenConns)
		}
		config.Database.MaxOpenConns = parsed
	}
	if value, ok := lookup(EnvDatabaseMaxIdleConns); ok {
		parsed, err := strconv.Atoi(value)
		if err != nil {
			return fmt.Errorf("parse %s: invalid integer", EnvDatabaseMaxIdleConns)
		}
		config.Database.MaxIdleConns = parsed
	}

	if value, ok := lookup(EnvLocalSessionsFile); ok {
		if value == "" {
			config.LocalSessions = nil
		} else {
			var approval sessionruntimes.LocalApproval
			if err := decodeStrictJSONFile(value, readFile, &approval, "local sessions file"); err != nil {
				return err
			}
			config.LocalSessions = &approval
		}
	}

	durations := []struct {
		name   string
		target *Duration
	}{
		{EnvReadHeaderTimeout, &config.HTTP.ReadHeaderTimeout},
		{EnvReadTimeout, &config.HTTP.ReadTimeout},
		{EnvWriteTimeout, &config.HTTP.WriteTimeout},
		{EnvIdleTimeout, &config.HTTP.IdleTimeout},
		{EnvShutdownTimeout, &config.HTTP.ShutdownTimeout},
		{EnvStreamPollInterval, &config.HTTP.StreamPollInterval},
		{EnvStreamHeartbeatInterval, &config.HTTP.StreamHeartbeatInterval},
		{EnvStreamWriteTimeout, &config.HTTP.StreamWriteTimeout},
		{EnvStreamQueryTimeout, &config.HTTP.StreamQueryTimeout},
		{EnvStreamLifetime, &config.HTTP.StreamLifetime},
	}
	for _, item := range durations {
		if value, ok := lookup(item.name); ok {
			parsed, err := time.ParseDuration(value)
			if err != nil {
				return fmt.Errorf("parse %s: invalid duration", item.name)
			}
			*item.target = Duration(parsed)
		}
	}
	if err := applyKubernetesEnvironment(&config.Kubernetes, lookup); err != nil {
		return err
	}
	return config.Runtime.configure(lookup)
}

func stringValue(lookup func(string) (string, bool), name string, set func(string)) {
	if value, ok := lookup(name); ok {
		set(value)
	}
}

// KubernetesConfig returns the validated Kubernetes connection configuration.
func (c Config) KubernetesConfig() (Kubernetes, error) {
	if c.Kubernetes == nil {
		return Kubernetes{}, errors.New("kubernetes configuration is required")
	}
	k := c.Kubernetes.ToKubernetes()
	return k, k.Validate()
}

// Validate rejects ambiguous or unsafe configurations.
func (c Config) Validate() error {
	switch c.Environment {
	case EnvironmentDevelopment, EnvironmentTest, EnvironmentProduction:
	default:
		return errors.New("environment must be development, test, or production")
	}
	if err := c.Logging.Validate(); err != nil {
		return err
	}
	if err := c.validateAuthentication(); err != nil {
		return err
	}
	if c.LocalSessions != nil && (c.Authentication.Mode != AuthenticationLocal || !c.Database.URL.IsSet()) {
		return errors.New("local_sessions requires local authentication and a database URL")
	}
	if c.Kubernetes != nil {
		if err := c.Kubernetes.ToKubernetes().Validate(); err != nil {
			return err
		}
	}

	host, port, err := net.SplitHostPort(c.HTTP.ListenAddress)
	if len(c.HTTP.ListenAddress) > maxListenAddressBytes {
		return errors.New("http.listen_address is too long")
	}
	if err != nil || port == "" {
		return errors.New("http.listen_address must be a host:port")
	}
	if parsedPort, err := strconv.ParseUint(port, 10, 16); err != nil || parsedPort == 0 {
		return errors.New("http.listen_address must use a valid non-zero port")
	}
	if c.Environment == EnvironmentProduction {
		ip := net.ParseIP(host)
		if host == "localhost" || (ip != nil && ip.IsLoopback()) {
			return errors.New("production http.listen_address must not be loopback")
		}
		if !c.Database.URL.IsSet() {
			return errors.New("database.url is required in production")
		}
	}
	if c.Database.URL.IsSet() {
		if len(c.Database.URL.Reveal()) > maxDatabaseURLBytes {
			return errors.New("database.url is too long")
		}
		databaseURL, err := url.Parse(c.Database.URL.Reveal())
		if err != nil || (databaseURL.Scheme != "postgres" && databaseURL.Scheme != "postgresql") || databaseURL.Host == "" || databaseURL.Path == "" || databaseURL.Path == "/" || databaseURL.Fragment != "" {
			return errors.New("database.url must be a postgres URL with host and database name")
		}
	}
	if c.Database.MaxOpenConns < 1 || c.Database.MaxOpenConns > 256 {
		return errors.New("database.max_open_conns must be between 1 and 256")
	}
	if c.Database.MaxIdleConns < 0 || c.Database.MaxIdleConns > c.Database.MaxOpenConns {
		return errors.New("database.max_idle_conns must be between 0 and database.max_open_conns")
	}

	durations := []struct {
		name     string
		value    Duration
		min, max time.Duration
	}{
		{"http.read_header_timeout", c.HTTP.ReadHeaderTimeout, time.Nanosecond, 10 * time.Minute},
		{"http.read_timeout", c.HTTP.ReadTimeout, time.Nanosecond, 10 * time.Minute},
		{"http.write_timeout", c.HTTP.WriteTimeout, time.Nanosecond, 10 * time.Minute},
		{"http.idle_timeout", c.HTTP.IdleTimeout, time.Nanosecond, 10 * time.Minute},
		{"http.shutdown_timeout", c.HTTP.ShutdownTimeout, time.Nanosecond, 10 * time.Minute},
		{"http.stream_poll_interval", c.HTTP.StreamPollInterval, 100 * time.Millisecond, 30 * time.Second},
		{"http.stream_heartbeat_interval", c.HTTP.StreamHeartbeatInterval, time.Second, 5 * time.Minute},
		{"http.stream_write_timeout", c.HTTP.StreamWriteTimeout, time.Second, 2 * time.Minute},
		{"http.stream_query_timeout", c.HTTP.StreamQueryTimeout, time.Second, time.Minute},
		{"http.stream_lifetime", c.HTTP.StreamLifetime, 10 * time.Second, time.Hour},
	}
	for _, item := range durations {
		if item.value <= 0 {
			return fmt.Errorf("%s must be positive", item.name)
		}
		d := item.value.Duration()
		if d < item.min || d > item.max {
			return fmt.Errorf("%s must be between %s and %s", item.name, item.min, item.max)
		}
	}
	return nil
}

// Secrets returns exact loaded secret values for log redaction.
func (c Config) Secrets() []string {
	var secrets []string
	if c.Authentication.Token.IsSet() {
		secrets = append(secrets, c.Authentication.Token.Reveal())
	}
	if c.Database.URL.IsSet() {
		secrets = append(secrets, c.Database.URL.Reveal())
		if databaseURL, err := url.Parse(c.Database.URL.Reveal()); err == nil && databaseURL.User != nil {
			if password, ok := databaseURL.User.Password(); ok && password != "" {
				secrets = append(secrets, password)
			}
		}
	}
	return secrets
}

// RedactText removes exact loaded secret values from a diagnostic string.
func (c Config) RedactText(value string) string {
	for _, secret := range c.Secrets() {
		value = strings.ReplaceAll(value, secret, "[REDACTED]")
	}
	return value
}
