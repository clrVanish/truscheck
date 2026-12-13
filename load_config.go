package main

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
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
)

var (
	errInvalidHTTPAddr = errors.New("invalid HTTP_ADDR, expected address in host:port format")
	errInvalidLogLevel = errors.New("incorrect logging level")
)

type config struct {
	Addr     string
	LogLevel *slog.Level
}

// loadConfig reads and validates application configuration from environment variables.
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

	return config{
		Addr:     validatedAddr,
		LogLevel: &logLevel,
	}, nil
}

// parseHTTPAddr validates an HTTP server address and its port.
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

// parseLogLevel converts a supported logging level into slog.Level.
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
