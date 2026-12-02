package middleware

import (
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/handler"
)

// AccessTokenVerifier verifies a JWT Bearer access token and returns the authenticated user ID.
type AccessTokenVerifier interface {
	VerifyAccessToken(tokenStr string) (uuid.UUID, error)
}

// RequireAuth validates the Authorization Bearer token and attaches the verified user_id to the request context.
func RequireAuth(verifier AccessTokenVerifier) gin.HandlerFunc {
	return func(c *gin.Context) {
		if verifier == nil {
			handler.RespondError(c, apperror.Unauthenticated("Authentication required"))
			return
		}

		rawHeader := strings.TrimSpace(c.GetHeader("Authorization"))
		const bearerPrefix = "Bearer "
		if len(rawHeader) <= len(bearerPrefix) || !strings.EqualFold(rawHeader[:len(bearerPrefix)], bearerPrefix) {
			handler.RespondError(c, apperror.Unauthenticated("Missing or malformed Authorization header"))
			return
		}

		tokenStr := strings.TrimSpace(rawHeader[len(bearerPrefix):])
		userID, err := verifier.VerifyAccessToken(tokenStr)
		if err != nil || userID == uuid.Nil {
			handler.RespondError(c, apperror.Unauthenticated("Invalid or expired access token"))
			return
		}

		handler.SetAuthenticatedUserID(c, userID)
		c.Request = c.Request.WithContext(WithUserID(c.Request.Context(), userID.String()))
		c.Next()
	}
}
