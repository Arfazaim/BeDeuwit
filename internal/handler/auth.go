package handler

import (
	"context"
	"errors"
	"io"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/dto"
	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/service"
)

// AuthUseCase defines authentication operations consumed by AuthHandler.
type AuthUseCase interface {
	Register(ctx context.Context, in service.RegisterInput) (entity.AuthResult, error)
	Login(ctx context.Context, in service.LoginInput) (entity.AuthResult, error)
	Refresh(ctx context.Context, in service.RefreshInput) (entity.TokenPair, error)
	Logout(ctx context.Context, userID uuid.UUID, rawRefreshToken string) error
	GetCurrentUser(ctx context.Context, userID uuid.UUID) (entity.User, error)
	UpdateProfile(ctx context.Context, userID uuid.UUID, in service.UpdateProfileInput) (entity.User, error)
	ChangePassword(ctx context.Context, userID uuid.UUID, in service.ChangePasswordInput) error
}

// AuthHandler handles HTTP endpoints for registration, login, token rotation, logout, and /me.
type AuthHandler struct {
	auth AuthUseCase
}

// NewAuthHandler constructs an AuthHandler backed by auth.
func NewAuthHandler(auth AuthUseCase) *AuthHandler {
	return &AuthHandler{auth: auth}
}

// Register handles POST /api/v1/auth/register.
func (h *AuthHandler) Register(c *gin.Context) {
	var req dto.RegisterRequest
	if !bindJSON(c, &req) {
		return
	}

	res, err := h.auth.Register(c.Request.Context(), service.RegisterInput{
		Email:     req.Email,
		Password:  req.Password,
		Name:      req.Name,
		UserAgent: c.Request.UserAgent(),
	})
	if err != nil {
		RespondError(c, err)
		return
	}

	Created(c, dto.NewAuthResponse(res))
}

// Login handles POST /api/v1/auth/login.
func (h *AuthHandler) Login(c *gin.Context) {
	var req dto.LoginRequest
	if !bindJSON(c, &req) {
		return
	}

	res, err := h.auth.Login(c.Request.Context(), service.LoginInput{
		Email:     req.Email,
		Password:  req.Password,
		UserAgent: c.Request.UserAgent(),
	})
	if err != nil {
		RespondError(c, err)
		return
	}

	OK(c, dto.NewAuthResponse(res))
}

// Refresh handles POST /api/v1/auth/refresh.
func (h *AuthHandler) Refresh(c *gin.Context) {
	var req dto.RefreshRequest
	if !bindJSON(c, &req) {
		return
	}

	pair, err := h.auth.Refresh(c.Request.Context(), service.RefreshInput{
		RefreshToken: req.RefreshToken,
		UserAgent:    c.Request.UserAgent(),
	})
	if err != nil {
		RespondError(c, err)
		return
	}

	OK(c, dto.NewTokenPairResponse(pair))
}

// Logout handles POST /api/v1/auth/logout.
func (h *AuthHandler) Logout(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	var req dto.LogoutRequest
	if c.Request.ContentLength != 0 && c.Request.Body != nil {
		if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
			RespondError(c, apperror.Validation("Malformed JSON request body"))
			return
		}
	}

	if err := h.auth.Logout(c.Request.Context(), userID, req.RefreshToken); err != nil {
		RespondError(c, err)
		return
	}

	OK(c, statusPayload{Status: "logged_out"})
}

// Me handles GET /api/v1/me.
func (h *AuthHandler) Me(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	user, err := h.auth.GetCurrentUser(c.Request.Context(), userID)
	if err != nil {
		RespondError(c, err)
		return
	}

	OK(c, dto.NewUserResponse(user))
}

// UpdateMe handles PATCH /api/v1/me.
func (h *AuthHandler) UpdateMe(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	var req dto.UpdateProfileRequest
	if !bindJSON(c, &req) {
		return
	}

	user, err := h.auth.UpdateProfile(c.Request.Context(), userID, service.UpdateProfileInput{
		Name: req.Name,
	})
	if err != nil {
		RespondError(c, err)
		return
	}

	OK(c, dto.NewUserResponse(user))
}

// ChangePassword handles POST /api/v1/me/password.
func (h *AuthHandler) ChangePassword(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	var req dto.ChangePasswordRequest
	if !bindJSON(c, &req) {
		return
	}

	if err := h.auth.ChangePassword(c.Request.Context(), userID, service.ChangePasswordInput{
		CurrentPassword: req.CurrentPassword,
		NewPassword:     req.NewPassword,
	}); err != nil {
		RespondError(c, err)
		return
	}

	OK(c, statusPayload{Status: "password_updated"})
}
