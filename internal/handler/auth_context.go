package handler

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type authUserIDCtxKey struct{}

// SetAuthenticatedUserID stores the verified user ID in the Gin request context.
func SetAuthenticatedUserID(c *gin.Context, userID uuid.UUID) {
	ctx := context.WithValue(c.Request.Context(), authUserIDCtxKey{}, userID)
	c.Request = c.Request.WithContext(ctx)
}

// AuthenticatedUserID retrieves the verified user ID from the Gin request context.
func AuthenticatedUserID(c *gin.Context) (uuid.UUID, bool) {
	id, ok := c.Request.Context().Value(authUserIDCtxKey{}).(uuid.UUID)
	if !ok || id == uuid.Nil {
		return uuid.Nil, false
	}
	return id, true
}
