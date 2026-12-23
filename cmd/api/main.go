// Package main is the composition root for the BeDuwit HTTP API server.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ilota/beduwit-api/internal/auth"
	"github.com/ilota/beduwit-api/internal/config"
	"github.com/ilota/beduwit-api/internal/extractor"
	"github.com/ilota/beduwit-api/internal/extractor/llm"
	"github.com/ilota/beduwit-api/internal/extractor/ocr"
	"github.com/ilota/beduwit-api/internal/extractor/parser"
	"github.com/ilota/beduwit-api/internal/handler"
	"github.com/ilota/beduwit-api/internal/middleware"
	"github.com/ilota/beduwit-api/internal/platform/clock"
	"github.com/ilota/beduwit-api/internal/platform/database"
	"github.com/ilota/beduwit-api/internal/platform/logger"
	"github.com/ilota/beduwit-api/internal/repository/postgres"
	"github.com/ilota/beduwit-api/internal/router"
	"github.com/ilota/beduwit-api/internal/service"
	"github.com/ilota/beduwit-api/internal/storage"
)

const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 15 * time.Second
	writeTimeout      = 30 * time.Second
	idleTimeout       = 60 * time.Second
	shutdownTimeout   = 10 * time.Second
	maxHeaderBytes    = 1 << 20

	authIPRateLimitPerMin    = 20
	authEmailRateLimitPerMin = 5
	scanUserRateLimitPerMin  = 10
	rateLimitWindow          = time.Minute

	retentionInterval   = time.Hour
	retentionRunTimeout = 2 * time.Minute
)

func main() {
	if err := run(); err != nil {
		slog.New(slog.NewJSONHandler(os.Stderr, nil)).Error("server startup or runtime failed", slog.String("error", err.Error()))
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	log := logger.New(os.Stdout, cfg.LogLevel)

	if cfg.AppEnv != config.EnvDevelopment {
		gin.SetMode(gin.ReleaseMode)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := database.NewPool(ctx, cfg.DatabaseURL, cfg.DBMaxConns)
	if err != nil {
		return fmt.Errorf("init database: %w", err)
	}
	defer pool.Close()

	objStorage, err := initObjectStorage(cfg)
	if err != nil {
		return fmt.Errorf("init object storage: %w", err)
	}

	sysClock := clock.NewSystemClock()
	txMgr := database.NewTxManager(pool)

	pwHasher, err := auth.NewPasswordHasher()
	if err != nil {
		return fmt.Errorf("init password hasher: %w", err)
	}

	jwtMgr, err := auth.NewJWTManager(cfg.JWTAccessSecret, cfg.AccessTokenTTL, sysClock.Now)
	if err != nil {
		return fmt.Errorf("init jwt manager: %w", err)
	}

	userRepo := postgres.NewUserRepository(pool)
	refreshRepo := postgres.NewRefreshTokenRepository(pool)
	accountRepo := postgres.NewAccountRepository(pool)
	categoryRepo := postgres.NewCategoryRepository(pool)
	transactionRepo := postgres.NewTransactionRepository(pool)
	receiptRepo := postgres.NewReceiptRepository(pool)
	merchantRuleRepo := postgres.NewMerchantRuleRepository(pool)
	reportRepo := postgres.NewReportRepository(pool)

	extractPipeline := extractor.NewPipeline(
		ocr.NewEngine(cfg.OCRProvider),
		parser.NewRegistry(),
		llm.NewFallbackExtractor(llm.Config{
			Provider: cfg.LLMProvider,
			APIKey:   cfg.LLMAPIKey,
			Endpoint: cfg.LLMEndpoint,
			Model:    cfg.LLMModel,
		}),
	)

	authSvc := service.NewAuthService(service.AuthServiceDeps{
		TxMgr:         txMgr,
		Users:         userRepo,
		RefreshTokens: refreshRepo,
		Hasher:        pwHasher,
		JWTIssuer:     jwtMgr,
		RefreshCodec:  auth.NewRefreshTokenManager(),
		Clock:         sysClock,
		RefreshTTL:    cfg.RefreshTokenTTL,
	})
	accountSvc := service.NewAccountService(accountRepo, sysClock)
	categorySvc := service.NewCategoryService(categoryRepo, sysClock)
	transactionSvc := service.NewTransactionService(service.TransactionServiceDeps{
		TxMgr:         txMgr,
		Accounts:      accountRepo,
		Categories:    categoryRepo,
		Transactions:  transactionRepo,
		Receipts:      receiptRepo,
		MerchantRules: merchantRuleRepo,
		Clock:         sysClock,
	})
	receiptSvc := service.NewReceiptService(service.ReceiptServiceDeps{
		Sanitizer:     storage.NewImageSanitizer(),
		Storage:       objStorage,
		Extractor:     extractPipeline,
		Receipts:      receiptRepo,
		MerchantRules: merchantRuleRepo,
		Categories:    categoryRepo,
		Clock:         sysClock,
		ReceiptTTL:    cfg.ReceiptTTL(),
	})
	reportSvc := service.NewReportService(reportRepo, sysClock)
	userSvc := service.NewUserService(txMgr, userRepo, objStorage, log)
	retentionSvc := service.NewRetentionService(service.RetentionServiceDeps{
		Receipts:      receiptRepo,
		RefreshTokens: refreshRepo,
		Storage:       objStorage,
		Clock:         sysClock,
		Logger:        log,
	})

	ipLimiter := middleware.NewKeyRateLimiter(authIPRateLimitPerMin, rateLimitWindow, sysClock.Now)
	emailLimiter := middleware.NewKeyRateLimiter(authEmailRateLimitPerMin, rateLimitWindow, sysClock.Now)
	scanLimiter := middleware.NewKeyRateLimiter(scanUserRateLimitPerMin, rateLimitWindow, sysClock.Now)

	engine := router.New(router.Deps{
		Logger:             log,
		CORSAllowedOrigins: cfg.CORSAllowedOrigins,
		TrustedProxies:     cfg.TrustedProxies,
		MaxBodyBytes:       router.DefaultMaxJSONBodyBytes,
		HealthHandler:      handler.NewHealthHandler(pool, objStorage),
		AuthHandler:        handler.NewAuthHandler(authSvc),
		UserHandler:        handler.NewUserHandler(userSvc),
		AccountHandler:     handler.NewAccountHandler(accountSvc),
		CategoryHandler:    handler.NewCategoryHandler(categorySvc),
		TransactionHandler: handler.NewTransactionHandler(transactionSvc),
		ReceiptHandler:     handler.NewReceiptHandler(receiptSvc, cfg.MaxUploadBytes()),
		ReportHandler:      handler.NewReportHandler(reportSvc),
		TokenVerifier:      jwtMgr,
		AuthRateLimiter:    middleware.AuthRateLimit(ipLimiter, emailLimiter),
		ScanRateLimiter:    middleware.UserRateLimit(scanLimiter),
	})

	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.HTTPPort),
		Handler:           engine,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
	}

	var bgWG sync.WaitGroup
	bgWG.Add(1)
	go func() {
		defer bgWG.Done()
		runRetentionWorker(ctx, log, retentionSvc)
	}()

	errCh := make(chan error, 1)
	go func() {
		log.Info("starting http server", slog.Any("config", cfg))
		if serveErr := srv.ListenAndServe(); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
		close(errCh)
	}()

	select {
	case serveErr := <-errCh:
		stop()
		bgWG.Wait()
		if serveErr != nil {
			return fmt.Errorf("listen and serve: %w", serveErr)
		}
	case <-ctx.Done():
		log.Info("shutdown signal received, draining in-flight requests")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if shutdownErr := srv.Shutdown(shutdownCtx); shutdownErr != nil {
		bgWG.Wait()
		return fmt.Errorf("graceful shutdown: %w", shutdownErr)
	}

	bgWG.Wait()
	log.Info("server stopped cleanly")
	return nil
}

func runRetentionWorker(ctx context.Context, log *slog.Logger, svc *service.RetentionService) {
	ticker := time.NewTicker(retentionInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runCtx, cancel := context.WithTimeout(ctx, retentionRunTimeout)
			report, err := svc.RunOnce(runCtx)
			cancel()
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					log.Error("retention cleanup failed", slog.String("error", err.Error()))
				}
				continue
			}
			if report.ExpiredReceipts > 0 || report.DeletedTokens > 0 || report.FailedReceipts > 0 {
				log.Info("retention cleanup completed",
					slog.Int("expired_receipts", report.ExpiredReceipts),
					slog.Int("failed_receipts", report.FailedReceipts),
					slog.Int64("deleted_tokens", report.DeletedTokens),
				)
			}
		}
	}
}

// objectStorage combines receipt storage operations with a readiness ping.
type objectStorage interface {
	service.ReceiptObjectStorage
	Ping(ctx context.Context) error
}

func initObjectStorage(cfg config.Config) (objectStorage, error) {
	switch cfg.StorageDriver {
	case config.StorageLocal:
		return storage.NewLocalStorage(cfg.StorageLocalDir)
	case config.StorageS3:
		return storage.NewS3Storage(storage.S3Config{
			Endpoint:  cfg.S3Endpoint,
			Bucket:    cfg.S3Bucket,
			AccessKey: cfg.S3AccessKey,
			SecretKey: cfg.S3SecretKey,
		})
	default:
		return nil, fmt.Errorf("unsupported storage driver %q", cfg.StorageDriver)
	}
}
