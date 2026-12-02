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

// Deps groups dependencies required to build the HTTP router.
type Deps struct {
	Logger             *slog.Logger
	CORSAllowedOrigins []string
	MaxBodyBytes       int64
	HealthHandler      *handler.HealthHandler
	AuthHandler        *handler.AuthHandler
	AccountHandler     *handler.AccountHandler
	CategoryHandler    *handler.CategoryHandler
	TokenVerifier      middleware.AccessTokenVerifier
	AuthRateLimiter    gin.HandlerFunc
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

	r.Use(
		middleware.RequestID(),
		middleware.Logger(log),
		middleware.Recover(log),
		middleware.SecureHeaders(),
		middleware.CORS(deps.CORSAllowedOrigins),
		middleware.BodyLimit(maxBody),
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

	return r
}
