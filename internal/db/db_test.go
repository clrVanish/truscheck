package db

import (
	"context"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"truscheck/internal/config"
)

func TestNewDBPool(t *testing.T) {
	host := os.Getenv("TEST_DB_HOST")
	port := os.Getenv("TEST_DB_PORT")
	name := os.Getenv("TEST_DB_NAME")
	user := os.Getenv("TEST_DB_USER")
	password := os.Getenv("TEST_DB_PASSWORD")

	if host == "" || port == "" || name == "" || user == "" || password == "" {
		t.Skip("TEST_DB_* variables are not configured; skipping integration test")
	}

	cfg := config.DBConfig{
		Host:     host,
		Port:     port,
		Name:     name,
		User:     user,
		Password: password,
		SSLMode:  config.DefaultDBSSLMode,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// NewPool already pings the database.
	pool, err := NewPool(ctx, cfg)
	if err != nil {
		t.Fatalf("NewPool() error = %v", err)
	}
	defer pool.Close()
}

func TestNewDBPoolUnreachableHost(t *testing.T) {
	const secret = "secret-marker-password"

	// Take a free port and release it, so nothing listens there.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	host, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	cfg := config.DBConfig{
		Host:     host,
		Port:     port,
		Name:     config.DefaultDBName,
		User:     config.DefaultDBUser,
		Password: secret,
		SSLMode:  config.DefaultDBSSLMode,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	pool, err := NewPool(ctx, cfg)
	if err == nil {
		pool.Close()
		t.Fatal("NewPool() error = nil, want error")
	}

	if pool != nil {
		t.Error("NewPool() returned a pool together with an error")
	}

	if !strings.Contains(err.Error(), "ping database") {
		t.Errorf("error is not wrapped with context: %v", err)
	}

	if strings.Contains(err.Error(), secret) {
		t.Errorf("error must not contain the database password: %v", err)
	}
}

func TestNewDBPoolTimeout(t *testing.T) {
	const secret = "secret-marker-password"

	// The server accepts connections but never answers, so the connection
	// attempt can only end because of the context deadline.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	release := make(chan struct{})
	defer close(release)

	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}

			go func() {
				<-release
				_ = conn.Close()
			}()
		}
	}()

	host, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	cfg := config.DBConfig{
		Host:     host,
		Port:     port,
		Name:     config.DefaultDBName,
		User:     config.DefaultDBUser,
		Password: secret,
		SSLMode:  config.DefaultDBSSLMode,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	start := time.Now()

	pool, err := NewPool(ctx, cfg)
	if err == nil {
		pool.Close()
		t.Fatal("NewPool() error = nil, want timeout error")
	}

	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("NewPool() took %v, want it to stop near the context deadline", elapsed)
	}

	if strings.Contains(err.Error(), secret) {
		t.Errorf("error must not contain the database password: %v", err)
	}
}

func TestNewDBPoolConfig(t *testing.T) {
	cfg := config.DBConfig{
		Host:     config.DefaultDBHost,
		Port:     config.DefaultDBPort,
		Name:     config.DefaultDBName,
		User:     config.DefaultDBUser,
		Password: "test",
		SSLMode:  config.DefaultDBSSLMode,
	}

	poolConfig, err := NewPoolConfig(cfg)
	if err != nil {
		t.Fatalf("NewPoolConfig() error = %v", err)
	}

	if poolConfig.MaxConns != 10 {
		t.Errorf("MaxConns = %d, want 10", poolConfig.MaxConns)
	}

	if poolConfig.MinConns != 0 {
		t.Errorf("MinConns = %d, want 0", poolConfig.MinConns)
	}

	if poolConfig.MaxConnLifetime != time.Hour {
		t.Errorf("MaxConnLifetime = %v, want %v", poolConfig.MaxConnLifetime, time.Hour)
	}

	if poolConfig.MaxConnIdleTime != 30*time.Minute {
		t.Errorf("MaxConnIdleTime = %v, want %v", poolConfig.MaxConnIdleTime, 30*time.Minute)
	}

	if poolConfig.ConnConfig.Port != 5432 {
		t.Errorf("Port = %d, want 5432", poolConfig.ConnConfig.Port)
	}
}

func TestNewDBPoolConfig_InvalidPort(t *testing.T) {
	tests := []struct {
		name string
		port string
	}{
		{
			name: "zero port",
			port: "0",
		},
		{
			name: "non-numeric port",
			port: "abc",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.DBConfig{
				Host:     config.DefaultDBHost,
				Port:     tt.port,
				Name:     config.DefaultDBName,
				User:     config.DefaultDBUser,
				Password: "test",
			}

			_, err := NewPoolConfig(cfg)
			if err == nil {
				t.Fatal("NewPoolConfig() expected error, got nil")
			}
		})
	}
}

func TestNewDBPoolConfigSSLMode(t *testing.T) {
	tests := []struct {
		name       string
		sslMode    string
		wantTLS    bool
		wantVerify bool
	}{
		{
			name:    "disable",
			sslMode: "disable",
			wantTLS: false,
		},
		{
			name:    "require",
			sslMode: "require",
			wantTLS: true,
		},
		{
			name:       "verify-full",
			sslMode:    "verify-full",
			wantTLS:    true,
			wantVerify: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.DBConfig{
				Host:     config.DefaultDBHost,
				Port:     config.DefaultDBPort,
				Name:     config.DefaultDBName,
				User:     config.DefaultDBUser,
				Password: "test",
				SSLMode:  tc.sslMode,
			}

			poolConfig, err := NewPoolConfig(cfg)
			if err != nil {
				t.Fatalf("NewPoolConfig() error = %v", err)
			}

			gotTLS := poolConfig.ConnConfig.TLSConfig != nil

			if gotTLS != tc.wantTLS {
				t.Fatalf("TLSConfig present = %v, want %v", gotTLS, tc.wantTLS)
			}

			if !tc.wantTLS {
				return
			}

			if tc.wantVerify {
				if poolConfig.ConnConfig.TLSConfig.ServerName != config.DefaultDBHost {
					t.Errorf("TLSConfig.ServerName = %q, want %q",
						poolConfig.ConnConfig.TLSConfig.ServerName, config.DefaultDBHost)
				}

				if poolConfig.ConnConfig.TLSConfig.InsecureSkipVerify {
					t.Error("TLSConfig.InsecureSkipVerify = true, want false")
				}

				return
			}

			if !poolConfig.ConnConfig.TLSConfig.InsecureSkipVerify {
				t.Error("TLSConfig.InsecureSkipVerify = false, want true")
			}
		})
	}
}
