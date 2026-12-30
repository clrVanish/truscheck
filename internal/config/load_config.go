package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"time"
)

const (
	envHTTPAddr     = "HTTP_ADDR"
	DefaultHTTPAddr = ":5000"

	envLogLevel     = "LOG_LEVEL"
	DefaultLogLevel = slog.LevelInfo

	logLevelDebug = "DEBUG"
	logLevelInfo  = "INFO"
	logLevelWarn  = "WARN"
	logLevelError = "ERROR"

	envDBHost     = "DB_HOST"
	envDBPort     = "DB_PORT"
	envDBName     = "DB_NAME"
	envDBUser     = "DB_USER"
	envDBPassword = "DB_PASSWORD"
	envDBSSLMode  = "DB_SSLMODE"

	DefaultDBHost    = "localhost"
	DefaultDBPort    = "5432"
	DefaultDBName    = "truscheck"
	DefaultDBUser    = "truscheck"
	DefaultDBSSLMode = "disable"

	dbSSLModeDisable    = "disable"
	dbSSLModeAllow      = "allow"
	dbSSLModePrefer     = "prefer"
	dbSSLModeRequire    = "require"
	dbSSLModeVerifyCA   = "verify-ca"
	dbSSLModeVerifyFull = "verify-full"

	envCheckInCooldown     = "CHECKIN_COOLDOWN"
	DefaultCheckInCooldown = time.Hour

	envWebCookieSecure     = "WEB_COOKIE_SECURE"
	DefaultWebCookieSecure = true
)

var (
	ErrInvalidHTTPAddr   = errors.New("invalid HTTP_ADDR, expected address in host:port format")
	ErrInvalidLogLevel   = errors.New("incorrect logging level")
	ErrMissingDBPassword = errors.New("required environment variable DB_PASSWORD is not set")
	ErrEmptyDBVariable   = errors.New("database environment variable must not be empty")
	ErrInvalidDBSSLMode  = errors.New("invalid DB_SSLMODE, expected one of: disable, allow, prefer, require, verify-ca, verify-full")

	ErrInvalidCheckInCooldown = errors.New("invalid CHECKIN_COOLDOWN, expected positive duration in s, m or h (e.g. 30s, 15m, 2h, 1h30m)")

	ErrInvalidWebCookieSecure = errors.New("invalid WEB_COOKIE_SECURE, expected true or false")
)

type Config struct {
	Addr            string
	LogLevel        *slog.Level
	DB              DBConfig
	CheckInCooldown time.Duration
	WebCookieSecure bool
}

type DBConfig struct {
	Host     string
	Port     string
	Name     string
	User     string
	Password string
	SSLMode  string
}

func Load() (Config, error) {
	addr, addrIsSet := os.LookupEnv(envHTTPAddr)
	if !addrIsSet {
		addr = DefaultHTTPAddr
	}

	validatedAddr, err := parseHTTPAddr(addr)
	if err != nil {
		return Config{}, err
	}

	logLevelValue, logLevelIsSet := os.LookupEnv(envLogLevel)

	var logLevel slog.Level

	if !logLevelIsSet {
		logLevel = DefaultLogLevel
	} else {
		logLevel, err = parseLogLevel(logLevelValue)
		if err != nil {
			return Config{}, err
		}
	}

	db, err := loadDBConfig()
	if err != nil {
		return Config{}, err
	}

	cooldown := DefaultCheckInCooldown

	cooldownValue, cooldownIsSet := os.LookupEnv(envCheckInCooldown)
	if cooldownIsSet {
		cooldown, err = parseCheckInCooldown(cooldownValue)
		if err != nil {
			return Config{}, err
		}
	}

	cookieSecure := DefaultWebCookieSecure

	cookieSecureValue, cookieSecureIsSet := os.LookupEnv(envWebCookieSecure)
	if cookieSecureIsSet {
		cookieSecure, err = parseWebCookieSecure(cookieSecureValue)
		if err != nil {
			return Config{}, err
		}
	}

	return Config{
		Addr:            validatedAddr,
		LogLevel:        &logLevel,
		DB:              db,
		CheckInCooldown: cooldown,
		WebCookieSecure: cookieSecure,
	}, nil
}

func parseWebCookieSecure(value string) (bool, error) {
	switch value {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, fmt.Errorf("%w: %q", ErrInvalidWebCookieSecure, value)
	}
}

func lookupNonEmptyEnv(key, fallback string) (string, error) {
	value, isSet := os.LookupEnv(key)
	if !isSet {
		return fallback, nil
	}

	if value == "" {
		return "", fmt.Errorf("%w: %s", ErrEmptyDBVariable, key)
	}

	return value, nil
}

func loadDBConfig() (DBConfig, error) {
	host, err := lookupNonEmptyEnv(envDBHost, DefaultDBHost)
	if err != nil {
		return DBConfig{}, err
	}

	port, err := lookupNonEmptyEnv(envDBPort, DefaultDBPort)
	if err != nil {
		return DBConfig{}, err
	}

	name, err := lookupNonEmptyEnv(envDBName, DefaultDBName)
	if err != nil {
		return DBConfig{}, err
	}

	user, err := lookupNonEmptyEnv(envDBUser, DefaultDBUser)
	if err != nil {
		return DBConfig{}, err
	}

	password, passwordIsSet := os.LookupEnv(envDBPassword)
	if !passwordIsSet || password == "" {
		return DBConfig{}, ErrMissingDBPassword
	}

	sslMode, sslModeIsSet := os.LookupEnv(envDBSSLMode)
	if !sslModeIsSet {
		sslMode = DefaultDBSSLMode
	} else {
		parsedSSLMode, err := parseDBSSLMode(sslMode)
		if err != nil {
			return DBConfig{}, err
		}

		sslMode = parsedSSLMode
	}

	return DBConfig{
		Host:     host,
		Port:     port,
		Name:     name,
		User:     user,
		Password: password,
		SSLMode:  sslMode,
	}, nil
}

func parseDBSSLMode(value string) (string, error) {
	switch value {
	case dbSSLModeDisable, dbSSLModeAllow, dbSSLModePrefer,
		dbSSLModeRequire, dbSSLModeVerifyCA, dbSSLModeVerifyFull:
		return value, nil
	default:
		return "", fmt.Errorf("%w: %q", ErrInvalidDBSSLMode, value)
	}
}

func parseHTTPAddr(addr string) (string, error) {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("%w: %q: %w", ErrInvalidHTTPAddr, addr, err)
	}

	if port == "" {
		return "", fmt.Errorf("%w: %q", ErrInvalidHTTPAddr, addr)
	}

	for _, char := range port {
		if char < '0' || char > '9' {
			return "", fmt.Errorf("%w: %q", ErrInvalidHTTPAddr, addr)
		}
	}

	portNumber, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return "", fmt.Errorf("%w: %q: %w", ErrInvalidHTTPAddr, addr, err)
	}

	if portNumber == 0 {
		return "", fmt.Errorf("%w: port must be between 1 and 65535", ErrInvalidHTTPAddr)
	}

	return addr, nil
}

func parseLogLevel(value string) (slog.Level, error) {
	switch value {
	case logLevelDebug:
		return slog.LevelDebug, nil
	case logLevelInfo:
		return slog.LevelInfo, nil
	case logLevelWarn:
		return slog.LevelWarn, nil
	case logLevelError:
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("%w: %q", ErrInvalidLogLevel, value)
	}
}

func parseCheckInCooldown(value string) (time.Duration, error) {
	if !isCooldownSyntax(value) {
		return 0, fmt.Errorf("%w: %q", ErrInvalidCheckInCooldown, value)
	}

	duration, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("%w: %q", ErrInvalidCheckInCooldown, value)
	}

	if duration <= 0 {
		return 0, fmt.Errorf("%w: %q", ErrInvalidCheckInCooldown, value)
	}

	return duration, nil
}

func isCooldownSyntax(value string) bool {
	if value == "" {
		return false
	}

	digits := 0
	for _, char := range value {
		switch {
		case char >= '0' && char <= '9':
			digits++
		case char == 'h' || char == 'm' || char == 's':
			if digits == 0 {
				return false
			}

			digits = 0
		default:
			return false
		}
	}

	return digits == 0
}
