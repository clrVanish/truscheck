package main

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
	defaultHTTPAddr = ":5000"

	envLogLevel     = "LOG_LEVEL"
	defaultLogLevel = slog.LevelInfo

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

	defaultDBHost    = "localhost"
	defaultDBPort    = "5432"
	defaultDBName    = "truscheck"
	defaultDBUser    = "truscheck"
	defaultDBSSLMode = "disable"

	dbSSLModeDisable    = "disable"
	dbSSLModeAllow      = "allow"
	dbSSLModePrefer     = "prefer"
	dbSSLModeRequire    = "require"
	dbSSLModeVerifyCA   = "verify-ca"
	dbSSLModeVerifyFull = "verify-full"

	envCheckInCooldown     = "CHECKIN_COOLDOWN"
	defaultCheckInCooldown = time.Hour
)

var (
	errInvalidHTTPAddr   = errors.New("invalid HTTP_ADDR, expected address in host:port format")
	errInvalidLogLevel   = errors.New("incorrect logging level")
	errMissingDBPassword = errors.New("required environment variable DB_PASSWORD is not set")
	errEmptyDBVariable   = errors.New("database environment variable must not be empty")
	errInvalidDBSSLMode  = errors.New("invalid DB_SSLMODE, expected one of: disable, allow, prefer, require, verify-ca, verify-full")

	errInvalidCheckInCooldown = errors.New("invalid CHECKIN_COOLDOWN, expected positive duration in s, m or h (e.g. 30s, 15m, 2h, 1h30m)")
)

type config struct {
	Addr            string
	LogLevel        *slog.Level
	DB              dbConfig
	CheckInCooldown time.Duration
}

type dbConfig struct {
	Host     string
	Port     string
	Name     string
	User     string
	Password string
	SSLMode  string
}

func loadConfig() (config, error) {
	addr, addrIsSet := os.LookupEnv(envHTTPAddr)
	if !addrIsSet {
		addr = defaultHTTPAddr
	}

	validatedAddr, err := parseHTTPAddr(addr)
	if err != nil {
		return config{}, err
	}

	logLevelValue, logLevelIsSet := os.LookupEnv(envLogLevel)

	var logLevel slog.Level

	if !logLevelIsSet {
		logLevel = defaultLogLevel
	} else {
		logLevel, err = parseLogLevel(logLevelValue)
		if err != nil {
			return config{}, err
		}
	}

	db, err := loadDBConfig()
	if err != nil {
		return config{}, err
	}

	cooldown := defaultCheckInCooldown

	cooldownValue, cooldownIsSet := os.LookupEnv(envCheckInCooldown)
	if cooldownIsSet {
		cooldown, err = parseCheckInCooldown(cooldownValue)
		if err != nil {
			return config{}, err
		}
	}

	return config{
		Addr:            validatedAddr,
		LogLevel:        &logLevel,
		DB:              db,
		CheckInCooldown: cooldown,
	}, nil
}

func lookupNonEmptyEnv(key, fallback string) (string, error) {
	value, isSet := os.LookupEnv(key)
	if !isSet {
		return fallback, nil
	}

	if value == "" {
		return "", fmt.Errorf("%w: %s", errEmptyDBVariable, key)
	}

	return value, nil
}

func loadDBConfig() (dbConfig, error) {
	host, err := lookupNonEmptyEnv(envDBHost, defaultDBHost)
	if err != nil {
		return dbConfig{}, err
	}

	port, err := lookupNonEmptyEnv(envDBPort, defaultDBPort)
	if err != nil {
		return dbConfig{}, err
	}

	name, err := lookupNonEmptyEnv(envDBName, defaultDBName)
	if err != nil {
		return dbConfig{}, err
	}

	user, err := lookupNonEmptyEnv(envDBUser, defaultDBUser)
	if err != nil {
		return dbConfig{}, err
	}

	password, passwordIsSet := os.LookupEnv(envDBPassword)
	if !passwordIsSet || password == "" {
		return dbConfig{}, errMissingDBPassword
	}

	sslMode, sslModeIsSet := os.LookupEnv(envDBSSLMode)
	if !sslModeIsSet {
		sslMode = defaultDBSSLMode
	} else {
		parsedSSLMode, err := parseDBSSLMode(sslMode)
		if err != nil {
			return dbConfig{}, err
		}

		sslMode = parsedSSLMode
	}

	return dbConfig{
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
		return "", fmt.Errorf("%w: %q", errInvalidDBSSLMode, value)
	}
}

func parseHTTPAddr(addr string) (string, error) {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("%w: %q: %w", errInvalidHTTPAddr, addr, err)
	}

	if port == "" {
		return "", fmt.Errorf("%w: %q", errInvalidHTTPAddr, addr)
	}

	for _, char := range port {
		if char < '0' || char > '9' {
			return "", fmt.Errorf("%w: %q", errInvalidHTTPAddr, addr)
		}
	}

	portNumber, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return "", fmt.Errorf("%w: %q: %w", errInvalidHTTPAddr, addr, err)
	}

	if portNumber == 0 {
		return "", fmt.Errorf("%w: port must be between 1 and 65535", errInvalidHTTPAddr)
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
		return 0, fmt.Errorf("%w: %q", errInvalidLogLevel, value)
	}
}

func parseCheckInCooldown(value string) (time.Duration, error) {
	if !isCooldownSyntax(value) {
		return 0, fmt.Errorf("%w: %q", errInvalidCheckInCooldown, value)
	}

	duration, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("%w: %q", errInvalidCheckInCooldown, value)
	}

	if duration <= 0 {
		return 0, fmt.Errorf("%w: %q", errInvalidCheckInCooldown, value)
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
