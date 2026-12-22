package handler

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/ilota/beduwit-api/internal/apperror"
)

// UserEraser defines permanent account and data deletion operations consumed by UserHandler.
type UserEraser interface {
	DeleteAccount(ctx context.Context, userID uuid.UUID) error
}

// UserHandler handles user lifecycle endpoints such as UU PDP data erasure.
type UserHandler struct {
	users UserEraser
}

// NewUserHandler constructs a UserHandler.
func NewUserHandler(users UserEraser) *UserHandler {
	return &UserHandler{users: users}
}

// DeleteMe handles DELETE /api/v1/me, permanently deleting the authenticated user's account and data.
func (h *UserHandler) DeleteMe(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	if err := h.users.DeleteAccount(c.Request.Context(), userID); err != nil {
		RespondError(c, err)
		return
	}

	OK(c, statusPayload{Status: "deleted"})
}
