package main

import (
	"errors"
	"log/slog"
	"net"
	"os"
	"strconv"
)

const (
	envHTTPAddr        string     = "HTTP_ADDR"
	defaultHTTPAddr    string     = ":5000"
	errInvalidHTTPAddr string     = "invalid " + envHTTPAddr + ", expected address in host:port format"
	envLogLevel        string     = "LOG_LEVEL"
	defaultLogLevel    slog.Level = slog.LevelInfo
	errInvalidLogLevel string     = "Incorrect logging level"
)

type Config struct {
	Addr     string
	LogLevel slog.Level
}

func LoadConfig() (Config, error) {
	addr, addrIsSet := os.LookupEnv(envHTTPAddr)
	logLevel, logLevelIsSet := os.LookupEnv(envLogLevel)

	if !addrIsSet {
		addr = defaultHTTPAddr
	}

	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return Config{}, errors.New(errInvalidHTTPAddr)
	}

	n, err := strconv.Atoi(port)
	if err != nil {
		return Config{}, errors.New(errInvalidHTTPAddr)
	}
	if n < 1 || n > 65535 {
		return Config{}, errors.New(errInvalidHTTPAddr)
	}

	config := Config{}
	config.Addr = addr

	if !logLevelIsSet {
		config.LogLevel = defaultLogLevel
	} else {
		switch logLevel {
		case "DEBUG":
			config.LogLevel = slog.LevelDebug
		case "INFO":
			config.LogLevel = slog.LevelInfo
		case "WARN":
			config.LogLevel = slog.LevelWarn
		case "ERROR":
			config.LogLevel = slog.LevelError
		default:
			return Config{}, errors.New(errInvalidLogLevel)
		}
	}

	return config, nil
}
