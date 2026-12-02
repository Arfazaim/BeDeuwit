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
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ilota/beduwit-api/internal/auth"
	"github.com/ilota/beduwit-api/internal/config"
	"github.com/ilota/beduwit-api/internal/handler"
	"github.com/ilota/beduwit-api/internal/middleware"
	"github.com/ilota/beduwit-api/internal/platform/clock"
	"github.com/ilota/beduwit-api/internal/platform/database"
	"github.com/ilota/beduwit-api/internal/platform/logger"
	"github.com/ilota/beduwit-api/internal/repository/postgres"
	"github.com/ilota/beduwit-api/internal/router"
	"github.com/ilota/beduwit-api/internal/service"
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
	authRateLimitWindow      = time.Minute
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

	ipLimiter := middleware.NewKeyRateLimiter(authIPRateLimitPerMin, authRateLimitWindow, sysClock.Now)
	emailLimiter := middleware.NewKeyRateLimiter(authEmailRateLimitPerMin, authRateLimitWindow, sysClock.Now)

	engine := router.New(router.Deps{
		Logger:             log,
		CORSAllowedOrigins: cfg.CORSAllowedOrigins,
		MaxBodyBytes:       router.DefaultMaxJSONBodyBytes,
		HealthHandler:      handler.NewHealthHandler(pool),
		AuthHandler:        handler.NewAuthHandler(authSvc),
		AccountHandler:     handler.NewAccountHandler(accountSvc),
		CategoryHandler:    handler.NewCategoryHandler(categorySvc),
		TokenVerifier:      jwtMgr,
		AuthRateLimiter:    middleware.AuthRateLimit(ipLimiter, emailLimiter),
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
		if serveErr != nil {
			return fmt.Errorf("listen and serve: %w", serveErr)
		}
	case <-ctx.Done():
		log.Info("shutdown signal received, draining in-flight requests")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if shutdownErr := srv.Shutdown(shutdownCtx); shutdownErr != nil {
		return fmt.Errorf("graceful shutdown: %w", shutdownErr)
	}

	log.Info("server stopped cleanly")
	return nil
}
