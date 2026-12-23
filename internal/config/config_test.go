package config_test

import (
	"bytes"
	"log/slog"
	"testing"
	"time"

	"github.com/ilota/beduwit-api/internal/config"
)

func baseEnv() map[string]string {
	return map[string]string{
		"APP_ENV":              "development",
		"HTTP_PORT":            "8080",
		"LOG_LEVEL":            "info",
		"DATABASE_URL":         "postgres://beduwit:beduwit@localhost:5432/beduwit?sslmode=disable",
		"DB_MAX_CONNS":         "10",
		"JWT_ACCESS_SECRET":    "change-me",
		"ACCESS_TOKEN_TTL":     "15m",
		"REFRESH_TOKEN_TTL":    "720h",
		"CORS_ALLOWED_ORIGINS": "http://localhost:3000, https://app.beduwit.id/",
		"STORAGE_DRIVER":       "local",
		"STORAGE_LOCAL_DIR":    "./.data/uploads",
		"MAX_UPLOAD_MB":        "10",
		"OCR_PROVIDER":         "tesseract",
		"RECEIPT_TTL_HOURS":    "72",
	}
}

func mapLookup(env map[string]string) config.LookupFunc {
	return func(key string) (string, bool) {
		v, ok := env[key]
		return v, ok
	}
}

func TestLoadFrom_ValidDevelopmentDefaults(t *testing.T) {
	t.Parallel()

	env := map[string]string{
		"DATABASE_URL":         "postgres://beduwit:beduwit@localhost:5432/beduwit?sslmode=disable",
		"JWT_ACCESS_SECRET":    "change-me",
		"CORS_ALLOWED_ORIGINS": "http://localhost:3000/",
	}

	cfg, err := config.LoadFrom(mapLookup(env))
	if err != nil {
		t.Fatalf("expected valid config, got error: %v", err)
	}

	if cfg.AppEnv != config.EnvDevelopment {
		t.Errorf("AppEnv = %q, want %q", cfg.AppEnv, config.EnvDevelopment)
	}
	if cfg.HTTPPort != 8080 {
		t.Errorf("HTTPPort = %d, want 8080", cfg.HTTPPort)
	}
	if cfg.LogLevel != slog.LevelInfo {
		t.Errorf("LogLevel = %v, want INFO", cfg.LogLevel)
	}
	if cfg.DBMaxConns != 10 {
		t.Errorf("DBMaxConns = %d, want 10", cfg.DBMaxConns)
	}
	if cfg.AccessTokenTTL != 15*time.Minute {
		t.Errorf("AccessTokenTTL = %v, want 15m", cfg.AccessTokenTTL)
	}
	if cfg.RefreshTokenTTL != 720*time.Hour {
		t.Errorf("RefreshTokenTTL = %v, want 720h", cfg.RefreshTokenTTL)
	}
	if len(cfg.CORSAllowedOrigins) != 1 || cfg.CORSAllowedOrigins[0] != "http://localhost:3000" {
		t.Errorf("CORSAllowedOrigins = %v, want [http://localhost:3000]", cfg.CORSAllowedOrigins)
	}
	if cfg.MaxUploadBytes() != 10<<20 {
		t.Errorf("MaxUploadBytes = %d, want %d", cfg.MaxUploadBytes(), 10<<20)
	}
	if cfg.ReceiptTTL() != 72*time.Hour {
		t.Errorf("ReceiptTTL = %v, want 72h", cfg.ReceiptTTL())
	}
}

func TestLoadFrom_ValidationErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		mutate func(env map[string]string)
	}{
		{
			name:   "missing DATABASE_URL",
			mutate: func(e map[string]string) { delete(e, "DATABASE_URL") },
		},
		{
			name:   "invalid DATABASE_URL scheme",
			mutate: func(e map[string]string) { e["DATABASE_URL"] = "mysql://localhost:3306/db" },
		},
		{
			name:   "invalid APP_ENV",
			mutate: func(e map[string]string) { e["APP_ENV"] = "local" },
		},
		{
			name:   "invalid HTTP_PORT out of range",
			mutate: func(e map[string]string) { e["HTTP_PORT"] = "70000" },
		},
		{
			name:   "invalid LOG_LEVEL",
			mutate: func(e map[string]string) { e["LOG_LEVEL"] = "trace" },
		},
		{
			name: "production rejects weak JWT_ACCESS_SECRET",
			mutate: func(e map[string]string) {
				e["APP_ENV"] = "production"
				e["JWT_ACCESS_SECRET"] = "short-secret"
			},
		},
		{
			name: "production rejects default change-me secret",
			mutate: func(e map[string]string) {
				e["APP_ENV"] = "production"
				e["JWT_ACCESS_SECRET"] = "change-me"
			},
		},
		{
			name:   "CORS wildcard rejected",
			mutate: func(e map[string]string) { e["CORS_ALLOWED_ORIGINS"] = "*" },
		},
		{
			name:   "CORS origin with path rejected",
			mutate: func(e map[string]string) { e["CORS_ALLOWED_ORIGINS"] = "https://app.beduwit.id/v1" },
		},
		{
			name: "S3 storage driver requires credentials and bucket",
			mutate: func(e map[string]string) {
				e["STORAGE_DRIVER"] = "s3"
			},
		},
		{
			name: "LLM_PROVIDER requires LLM_API_KEY",
			mutate: func(e map[string]string) {
				e["LLM_PROVIDER"] = "gemini"
				e["LLM_API_KEY"] = ""
			},
		},
		{
			name:   "invalid OCR_PROVIDER",
			mutate: func(e map[string]string) { e["OCR_PROVIDER"] = "magic" },
		},
		{
			name:   "unimplemented OCR_PROVIDER cloud rejected",
			mutate: func(e map[string]string) { e["OCR_PROVIDER"] = "cloud" },
		},
		{
			name:   "excessive MAX_UPLOAD_MB",
			mutate: func(e map[string]string) { e["MAX_UPLOAD_MB"] = "500" },
		},
		{
			name:   "invalid TRUSTED_PROXIES entry",
			mutate: func(e map[string]string) { e["TRUSTED_PROXIES"] = "127.0.0.1,not-an-ip" },
		},
		{
			name:   "invalid LLM_ENDPOINT scheme",
			mutate: func(e map[string]string) { e["LLM_ENDPOINT"] = "ftp://example.com/v1" },
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := baseEnv()
			tc.mutate(env)
			if _, err := config.LoadFrom(mapLookup(env)); err == nil {
				t.Fatalf("expected error for case %q, got nil", tc.name)
			}
		})
	}
}

func TestConfig_LogValueRedactsSecrets(t *testing.T) {
	t.Parallel()

	env := baseEnv()
	env["JWT_ACCESS_SECRET"] = "super-secret-jwt-value-do-not-leak"
	env["LLM_PROVIDER"] = "gemini"
	env["LLM_API_KEY"] = "super-secret-llm-api-key"

	cfg, err := config.LoadFrom(mapLookup(env))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	log.Info("loaded config", slog.Any("config", cfg))

	out := buf.String()
	if bytes.Contains(buf.Bytes(), []byte("super-secret")) || bytes.Contains(buf.Bytes(), []byte("beduwit:beduwit")) {
		t.Fatalf("expected secrets to be omitted from logged config, got: %s", out)
	}
}

func TestLoadFrom_ValidProductionWithS3(t *testing.T) {
	t.Parallel()

	env := baseEnv()
	env["APP_ENV"] = "production"
	env["JWT_ACCESS_SECRET"] = "0123456789abcdef0123456789abcdef-strong-secret"
	env["STORAGE_DRIVER"] = "s3"
	env["S3_ENDPOINT"] = "https://s3.ap-southeast-3.amazonaws.com"
	env["S3_BUCKET"] = "beduwit-receipts"
	env["S3_ACCESS_KEY"] = "AKIAIOSFODNN7EXAMPLE"
	env["S3_SECRET_KEY"] = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
	env["TRUSTED_PROXIES"] = "10.0.0.0/8, 192.168.1.10"
	env["LLM_PROVIDER"] = "openai"
	env["LLM_API_KEY"] = "test-llm-key"
	env["LLM_ENDPOINT"] = "https://generativelanguage.googleapis.com/v1beta/openai/chat/completions"
	env["LLM_MODEL"] = "gemini-2.5-flash"

	cfg, err := config.LoadFrom(mapLookup(env))
	if err != nil {
		t.Fatalf("expected valid production S3 config, got error: %v", err)
	}
	if cfg.AppEnv != config.EnvProduction || cfg.StorageDriver != config.StorageS3 {
		t.Fatalf("unexpected parsed config: %+v", cfg)
	}
	if len(cfg.TrustedProxies) != 2 || cfg.TrustedProxies[0] != "10.0.0.0/8" || cfg.TrustedProxies[1] != "192.168.1.10" {
		t.Fatalf("unexpected TrustedProxies: %v", cfg.TrustedProxies)
	}
	if cfg.LLMEndpoint == "" || cfg.LLMModel != "gemini-2.5-flash" {
		t.Fatalf("unexpected LLM config: endpoint=%q model=%q", cfg.LLMEndpoint, cfg.LLMModel)
	}
}
