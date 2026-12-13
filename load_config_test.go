package main

import (
	"os"
	"testing"
)

func TestLoadConfigUsesDefaultLogLevel(t *testing.T) {
	t.Setenv(envHTTPAddr, defaultHTTPAddr)

	if err := os.Unsetenv(envLogLevel); err != nil {
		t.Fatal(err)
	}

	gotConfig, err := LoadConfig()

	if err != nil {
		t.Fatalf("run() error = %v, want nil", err)
	}

	configLogLevel := gotConfig.LogLevel
	wantLogLevel := defaultLogLevel

	if configLogLevel != wantLogLevel {
		t.Fatalf("got %s want %s", configLogLevel, wantLogLevel)
	}
}
