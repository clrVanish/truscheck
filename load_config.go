package main

import (
	"errors"
	"log/slog"
	"net"
	"os"
	"strconv"
)

const (
	envHTTPAddr     string     = "HTTP_ADDR"
	currentAddr     string     = ":5000"
	wrongAddr       string     = "invalid " + envHTTPAddr + ", expected address in host:port format"
	envLogLevel     string     = "LOG_LEVEL"
	defaultLogLevel slog.Level = slog.LevelInfo
)

type Config struct {
	Addr string
	LogLevel slog.Level
}

func LoadConfig() (config Config, err error) {
	addr, ok := os.LookupEnv(envHTTPAddr)

	if !ok {
		addr = currentAddr
	}

	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr, errors.New(wrongAddr)
	}

	n, err := strconv.Atoi(port)
	if err != nil {
		return addr, errors.New(wrongAddr)
	}
	if n < 1 || n > 65535 {
		return addr, errors.New(wrongAddr)
	}

	return addr, err
}
