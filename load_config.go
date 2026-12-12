package main

import (
	"errors"
	"net"
	"os"
	"strconv"
)

const (
	envHTTPAddr    string = "HTTP_ADDR"
	currentAddr string = ":5000"
	wrongAddr   string = "Неверный " + envHTTPAddr + ", ожидается адрес в формате host:port"
)

func LoadConfig() (addr string, err error) {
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
