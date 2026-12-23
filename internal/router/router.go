// Package router wires HTTP routes and middleware onto a Gin engine.
package router

import (
	"io"
	"log/slog"

	"github.com/gin-gonic/gin"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/handler"
	"github.com/ilota/beduwit-api/internal/middleware"
)

// DefaultMaxJSONBodyBytes is the default request body limit (1 MiB) for non-upload routes.
const DefaultMaxJSONBodyBytes int64 = 1 << 20

const receiptScanRoutePath = "/api/v1/receipts/scan"

// Deps groups dependencies required to build the HTTP router.
type Deps struct {
	Logger             *slog.Logger
	CORSAllowedOrigins []string
	TrustedProxies     []string
	MaxBodyBytes       int64
	HealthHandler      *handler.HealthHandler
	AuthHandler        *handler.AuthHandler
	UserHandler        *handler.UserHandler
	AccountHandler     *handler.AccountHandler
	CategoryHandler    *handler.CategoryHandler
	TransactionHandler *handler.TransactionHandler
	ReceiptHandler     *handler.ReceiptHandler
	ReportHandler      *handler.ReportHandler
	TokenVerifier      middleware.AccessTokenVerifier
	AuthRateLimiter    gin.HandlerFunc
	ScanRateLimiter    gin.HandlerFunc
}

// New constructs a Gin engine configured with global middleware and registered routes.
func New(deps Deps) *gin.Engine {
	log := deps.Logger
	if log == nil {
		log = slog.New(slog.NewJSONHandler(io.Discard, nil))
	}

	maxBody := deps.MaxBodyBytes
	if maxBody <= 0 {
		maxBody = DefaultMaxJSONBodyBytes
	}

	r := gin.New()
	// Trust no forwarding headers by default so X-Forwarded-For cannot spoof client IPs.
	_ = r.SetTrustedProxies(deps.TrustedProxies)

	r.Use(
		middleware.RequestID(),
		middleware.Logger(log),
		middleware.Recover(log),
		middleware.SecureHeaders(),
		middleware.CORS(deps.CORSAllowedOrigins),
		middleware.BodyLimit(maxBody, receiptScanRoutePath),
	)

	r.NoRoute(func(c *gin.Context) {
		handler.RespondError(c, apperror.NotFound("Route not found"))
	})

	if deps.HealthHandler != nil {
		r.GET("/healthz", deps.HealthHandler.Healthz)
		r.GET("/readyz", deps.HealthHandler.Readyz)
	}

	v1 := r.Group("/api/v1")

	if deps.AuthHandler != nil {
		authGroup := v1.Group("/auth")
		if deps.AuthRateLimiter != nil {
			authGroup.Use(deps.AuthRateLimiter)
		}
		authGroup.POST("/register", deps.AuthHandler.Register)
		authGroup.POST("/login", deps.AuthHandler.Login)
		authGroup.POST("/refresh", deps.AuthHandler.Refresh)
		authGroup.POST("/logout", middleware.RequireAuth(deps.TokenVerifier), deps.AuthHandler.Logout)
	}

	protected := v1.Group("")
	protected.Use(middleware.RequireAuth(deps.TokenVerifier))

	if deps.AuthHandler != nil {
		protected.GET("/me", deps.AuthHandler.Me)
		protected.PATCH("/me", deps.AuthHandler.UpdateMe)
		protected.POST("/me/password", deps.AuthHandler.ChangePassword)
	}
	if deps.UserHandler != nil {
		protected.DELETE("/me", deps.UserHandler.DeleteMe)
	}
	if deps.AccountHandler != nil {
		protected.GET("/accounts", deps.AccountHandler.List)
		protected.POST("/accounts", deps.AccountHandler.Create)
		protected.GET("/accounts/:id", deps.AccountHandler.GetByID)
		protected.PATCH("/accounts/:id", deps.AccountHandler.Update)
		protected.DELETE("/accounts/:id", deps.AccountHandler.Archive)
	}
	if deps.CategoryHandler != nil {
		protected.GET("/categories", deps.CategoryHandler.List)
		protected.POST("/categories", deps.CategoryHandler.Create)
		protected.PATCH("/categories/:id", deps.CategoryHandler.Update)
		protected.DELETE("/categories/:id", deps.CategoryHandler.Delete)
	}
	if deps.TransactionHandler != nil {
		protected.GET("/transactions", deps.TransactionHandler.List)
		protected.POST("/transactions", deps.TransactionHandler.Create)
		protected.GET("/transactions/:id", deps.TransactionHandler.GetByID)
		protected.PATCH("/transactions/:id", deps.TransactionHandler.Update)
		protected.DELETE("/transactions/:id", deps.TransactionHandler.Delete)
		protected.POST("/transfers", deps.TransactionHandler.CreateTransfer)
		protected.POST("/accounts/:id/adjust-balance", deps.TransactionHandler.AdjustBalance)
	}
	if deps.ReceiptHandler != nil {
		if deps.ScanRateLimiter != nil {
			protected.POST("/receipts/scan", deps.ScanRateLimiter, deps.ReceiptHandler.Scan)
		} else {
			protected.POST("/receipts/scan", deps.ReceiptHandler.Scan)
		}
		protected.GET("/receipts/:id", deps.ReceiptHandler.GetByID)
		protected.GET("/receipts/:id/image", deps.ReceiptHandler.GetImage)
	}
	if deps.ReportHandler != nil {
		protected.GET("/reports/summary", deps.ReportHandler.Summary)
	}

	return r
}
