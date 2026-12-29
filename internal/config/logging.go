package config

import (
	"errors"
	"log/slog"
)

const (
	EnvLogLevel = "THINKPIXELAR_LOG_LEVEL"

	LogLevelDebug = "debug"
	LogLevelInfo  = "info"
	LogLevelWarn  = "warn"
	LogLevelError = "error"
)

// LoggingConfig configures structured service logging.
type LoggingConfig struct {
	Level string `json:"level"`
}

func defaultLoggingConfig() LoggingConfig {
	return LoggingConfig{Level: LogLevelInfo}
}

func applyLoggingEnvironment(c *LoggingConfig, lookup func(string) (string, bool)) {
	stringValue(lookup, EnvLogLevel, func(value string) { c.Level = value })
}

// Validate ensures the configured log level is supported.
func (c LoggingConfig) Validate() error {
	_, err := c.SlogLevel()
	return err
}

// SlogLevel maps the validated log level string to a slog.Level.
func (c LoggingConfig) SlogLevel() (slog.Level, error) {
	switch c.Level {
	case LogLevelDebug:
		return slog.LevelDebug, nil
	case LogLevelInfo:
		return slog.LevelInfo, nil
	case LogLevelWarn:
		return slog.LevelWarn, nil
	case LogLevelError:
		return slog.LevelError, nil
	default:
		return slog.LevelInfo, errors.New("logging.level must be debug, info, warn, or error")
	}
}
