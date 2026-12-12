package main

import (
	"os"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	tests := []struct {
		name     string
		envValue string
		unsetEnv bool
		wantAddr string
		wantErr  string
	}{
		{name: "Корректный адрес", envValue: "127.0.0.1:8080", wantAddr: "127.0.0.1:8080"},
		{name: "Переменная отсутствует", unsetEnv: true, wantAddr: ":5000"},
		{name: "Пустой адрес", envValue: "", wantErr: wrongAddr},
		{name: "Адрес без порта", envValue: "127.0.0.1", wantAddr: "127.0.0.1", wantErr: wrongAddr},
		{name: "Порт не является числом", envValue: ":abc", wantAddr: ":abc", wantErr: wrongAddr},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(envHTTPAddr, tc.envValue)

			if tc.unsetEnv {
				if err := os.Unsetenv(envHTTPAddr); err != nil {
					t.Fatalf("failed to unset environment: %v", err)
				}
			}

			gotAddr, gotErr := LoadConfig()

			if tc.wantErr == "" {
				if gotErr != nil {
					t.Fatalf("unexpected error: %v", gotErr)
				}
			} else {
				if gotErr == nil {
					t.Fatalf("expected error, got nil")
				}
				if gotErr.Error() != tc.wantErr {
					t.Fatalf("got %s want %s", gotErr, tc.wantErr)
				}
			}

			if gotAddr != tc.wantAddr {
				t.Fatalf("got %s want %s", gotAddr, tc.wantAddr)
			}
		})
	}
}