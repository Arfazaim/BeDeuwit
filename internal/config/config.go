// Package config parses and validates application configuration from environment variables once at startup.
package config

import (
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Environment names.
const (
	EnvDevelopment = "development"
	EnvStaging     = "staging"
	EnvProduction  = "production"
)

// Storage driver names.
const (
	StorageLocal = "local"
	StorageS3    = "s3"
)

// OCR provider names.
const (
	OCRTesseract = "tesseract"
	OCRCloud     = "cloud"
	OCRClient    = "client"
)

const (
	defaultJWTSecretPlaceholder = "change-me"
	minProductionSecretLen      = 32
	maxUploadLimitMB            = 100
)

// LookupFunc looks up an environment variable by key.
type LookupFunc func(key string) (string, bool)

// Config holds validated application configuration.
type Config struct {
	AppEnv   string
	HTTPPort int
	LogLevel slog.Level

	DatabaseURL string
	DBMaxConns  int32

	JWTAccessSecret string
	AccessTokenTTL  time.Duration
	RefreshTokenTTL time.Duration

	CORSAllowedOrigins []string
	TrustedProxies     []string

	StorageDriver   string
	StorageLocalDir string
	S3Endpoint      string
	S3Bucket        string
	S3AccessKey     string
	S3SecretKey     string

	MaxUploadMB     int64
	OCRProvider     string
	LLMProvider     string
	LLMAPIKey       string
	LLMEndpoint     string
	LLMModel        string
	ReceiptTTLHours int
}

// Load parses and validates configuration from process environment variables.
func Load() (Config, error) {
	return LoadFrom(os.LookupEnv)
}

// LoadFrom parses and validates configuration using the provided lookup function.
func LoadFrom(lookup LookupFunc) (Config, error) {
	var errs []string
	cfg := Config{}

	get := func(key, fallback string) string {
		if v, ok := lookup(key); ok {
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				return trimmed
			}
		}
		return fallback
	}

	raw := func(key string) string {
		v, _ := lookup(key)
		return strings.TrimSpace(v)
	}

	cfg.AppEnv = get("APP_ENV", EnvDevelopment)
	switch cfg.AppEnv {
	case EnvDevelopment, EnvStaging, EnvProduction:
	default:
		errs = append(errs, fmt.Sprintf("APP_ENV must be one of development, staging, production (got %q)", cfg.AppEnv))
	}

	portStr := get("HTTP_PORT", "8080")
	if port, err := strconv.Atoi(portStr); err != nil || port < 1 || port > 65535 {
		errs = append(errs, fmt.Sprintf("HTTP_PORT must be an integer between 1 and 65535 (got %q)", portStr))
	} else {
		cfg.HTTPPort = port
	}

	levelStr := strings.ToLower(get("LOG_LEVEL", "info"))
	switch levelStr {
	case "debug":
		cfg.LogLevel = slog.LevelDebug
	case "info":
		cfg.LogLevel = slog.LevelInfo
	case "warn":
		cfg.LogLevel = slog.LevelWarn
	case "error":
		cfg.LogLevel = slog.LevelError
	default:
		errs = append(errs, fmt.Sprintf("LOG_LEVEL must be one of debug, info, warn, error (got %q)", levelStr))
	}

	cfg.DatabaseURL = raw("DATABASE_URL")
	if cfg.DatabaseURL == "" {
		errs = append(errs, "DATABASE_URL is required")
	} else if u, err := url.Parse(cfg.DatabaseURL); err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Host == "" {
		errs = append(errs, "DATABASE_URL must be a valid postgres:// or postgresql:// URL")
	}

	maxConnsStr := get("DB_MAX_CONNS", "10")
	if maxConns, err := strconv.ParseInt(maxConnsStr, 10, 32); err != nil || maxConns < 1 {
		errs = append(errs, fmt.Sprintf("DB_MAX_CONNS must be a positive integer (got %q)", maxConnsStr))
	} else {
		cfg.DBMaxConns = int32(maxConns)
	}

	cfg.JWTAccessSecret = raw("JWT_ACCESS_SECRET")
	if cfg.JWTAccessSecret == "" {
		errs = append(errs, "JWT_ACCESS_SECRET is required")
	} else if cfg.AppEnv != EnvDevelopment {
		if cfg.JWTAccessSecret == defaultJWTSecretPlaceholder || len(cfg.JWTAccessSecret) < minProductionSecretLen {
			errs = append(errs, fmt.Sprintf("JWT_ACCESS_SECRET must be at least %d bytes and not %q outside development", minProductionSecretLen, defaultJWTSecretPlaceholder))
		}
	}

	accessTTLStr := get("ACCESS_TOKEN_TTL", "15m")
	if d, err := time.ParseDuration(accessTTLStr); err != nil || d <= 0 {
		errs = append(errs, fmt.Sprintf("ACCESS_TOKEN_TTL must be a positive duration (got %q)", accessTTLStr))
	} else {
		cfg.AccessTokenTTL = d
	}

	refreshTTLStr := get("REFRESH_TOKEN_TTL", "720h")
	if d, err := time.ParseDuration(refreshTTLStr); err != nil || d <= 0 {
		errs = append(errs, fmt.Sprintf("REFRESH_TOKEN_TTL must be a positive duration (got %q)", refreshTTLStr))
	} else {
		cfg.RefreshTokenTTL = d
	}

	originsRaw := raw("CORS_ALLOWED_ORIGINS")
	if originsRaw == "" {
		errs = append(errs, "CORS_ALLOWED_ORIGINS is required")
	} else {
		for _, part := range strings.Split(originsRaw, ",") {
			origin := strings.TrimRight(strings.TrimSpace(part), "/")
			if origin == "" {
				continue
			}
			if origin == "*" {
				errs = append(errs, "CORS_ALLOWED_ORIGINS must not contain wildcard '*'")
				continue
			}
			u, err := url.Parse(origin)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Path != "" || u.RawQuery != "" {
				errs = append(errs, fmt.Sprintf("CORS_ALLOWED_ORIGINS contains invalid origin %q", part))
				continue
			}
			cfg.CORSAllowedOrigins = append(cfg.CORSAllowedOrigins, origin)
		}
		if len(cfg.CORSAllowedOrigins) == 0 && len(errs) == 0 {
			errs = append(errs, "CORS_ALLOWED_ORIGINS must list at least one valid origin")
		}
	}

	if proxiesRaw := raw("TRUSTED_PROXIES"); proxiesRaw != "" {
		for _, part := range strings.Split(proxiesRaw, ",") {
			proxy := strings.TrimSpace(part)
			if proxy == "" {
				continue
			}
			if net.ParseIP(proxy) == nil {
				if _, _, err := net.ParseCIDR(proxy); err != nil {
					errs = append(errs, fmt.Sprintf("TRUSTED_PROXIES contains invalid IP or CIDR %q", part))
					continue
				}
			}
			cfg.TrustedProxies = append(cfg.TrustedProxies, proxy)
		}
	}

	cfg.StorageDriver = get("STORAGE_DRIVER", StorageLocal)
	cfg.StorageLocalDir = get("STORAGE_LOCAL_DIR", "./.data/uploads")
	cfg.S3Endpoint = raw("S3_ENDPOINT")
	cfg.S3Bucket = raw("S3_BUCKET")
	cfg.S3AccessKey = raw("S3_ACCESS_KEY")
	cfg.S3SecretKey = raw("S3_SECRET_KEY")

	switch cfg.StorageDriver {
	case StorageLocal:
		if cfg.StorageLocalDir == "" {
			errs = append(errs, "STORAGE_LOCAL_DIR is required when STORAGE_DRIVER=local")
		}
	case StorageS3:
		if cfg.S3Bucket == "" {
			errs = append(errs, "S3_BUCKET is required when STORAGE_DRIVER=s3")
		}
		if cfg.S3AccessKey == "" {
			errs = append(errs, "S3_ACCESS_KEY is required when STORAGE_DRIVER=s3")
		}
		if cfg.S3SecretKey == "" {
			errs = append(errs, "S3_SECRET_KEY is required when STORAGE_DRIVER=s3")
		}
	default:
		errs = append(errs, fmt.Sprintf("STORAGE_DRIVER must be local or s3 (got %q)", cfg.StorageDriver))
	}

	maxUploadStr := get("MAX_UPLOAD_MB", "10")
	if mb, err := strconv.ParseInt(maxUploadStr, 10, 64); err != nil || mb < 1 || mb > maxUploadLimitMB {
		errs = append(errs, fmt.Sprintf("MAX_UPLOAD_MB must be between 1 and %d (got %q)", maxUploadLimitMB, maxUploadStr))
	} else {
		cfg.MaxUploadMB = mb
	}

	cfg.OCRProvider = get("OCR_PROVIDER", OCRTesseract)
	switch cfg.OCRProvider {
	case OCRTesseract, OCRClient:
	case OCRCloud:
		errs = append(errs, "OCR_PROVIDER=cloud is not implemented yet; use tesseract or client")
	default:
		errs = append(errs, fmt.Sprintf("OCR_PROVIDER must be one of tesseract, client (got %q)", cfg.OCRProvider))
	}

	cfg.LLMProvider = raw("LLM_PROVIDER")
	cfg.LLMAPIKey = raw("LLM_API_KEY")
	cfg.LLMEndpoint = raw("LLM_ENDPOINT")
	cfg.LLMModel = raw("LLM_MODEL")
	if cfg.LLMProvider != "" && cfg.LLMAPIKey == "" {
		errs = append(errs, "LLM_API_KEY is required when LLM_PROVIDER is set")
	}
	if cfg.LLMEndpoint != "" {
		if u, err := url.Parse(cfg.LLMEndpoint); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			errs = append(errs, "LLM_ENDPOINT must be a valid http:// or https:// URL")
		}
	}

	receiptTTLStr := get("RECEIPT_TTL_HOURS", "72")
	if hours, err := strconv.Atoi(receiptTTLStr); err != nil || hours < 1 {
		errs = append(errs, fmt.Sprintf("RECEIPT_TTL_HOURS must be a positive integer (got %q)", receiptTTLStr))
	} else {
		cfg.ReceiptTTLHours = hours
	}

	if len(errs) > 0 {
		return Config{}, fmt.Errorf("invalid configuration: %s", strings.Join(errs, "; "))
	}

	return cfg, nil
}

// MaxUploadBytes returns the maximum allowed upload payload in bytes.
func (c Config) MaxUploadBytes() int64 {
	return c.MaxUploadMB << 20
}

// ReceiptTTL returns the unconfirmed receipt expiration duration.
func (c Config) ReceiptTTL() time.Duration {
	return time.Duration(c.ReceiptTTLHours) * time.Hour
}

// LogValue implements slog.LogValuer to prevent accidental secret leakage in logs.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("app_env", c.AppEnv),
		slog.Int("http_port", c.HTTPPort),
		slog.String("log_level", c.LogLevel.String()),
		slog.Int("db_max_conns", int(c.DBMaxConns)),
		slog.String("storage_driver", c.StorageDriver),
		slog.Int64("max_upload_mb", c.MaxUploadMB),
		slog.String("ocr_provider", c.OCRProvider),
		slog.Bool("llm_enabled", c.LLMProvider != ""),
		slog.String("llm_model", c.LLMModel),
		slog.Int("trusted_proxies_count", len(c.TrustedProxies)),
	)
}
