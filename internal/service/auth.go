package service

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/entity"
)

const (
	minPasswordRunes = 8
	maxPasswordBytes = 128
	maxNameRunes     = 100
	maxUserAgentLen  = 512
)

// UserRepository defines user persistence operations consumed by AuthService.
type UserRepository interface {
	Create(ctx context.Context, user entity.User) (entity.User, error)
	GetByEmail(ctx context.Context, email string) (entity.User, error)
	GetByID(ctx context.Context, id uuid.UUID) (entity.User, error)
	UpdateName(ctx context.Context, id uuid.UUID, name string, updatedAt time.Time) (entity.User, error)
	UpdatePasswordHash(ctx context.Context, id uuid.UUID, passwordHash string, updatedAt time.Time) error
}

// RefreshTokenRepository defines refresh token persistence operations consumed by AuthService.
type RefreshTokenRepository interface {
	Create(ctx context.Context, tok entity.RefreshToken) (entity.RefreshToken, error)
	GetByHashForUpdate(ctx context.Context, tokenHash string) (entity.RefreshToken, error)
	RevokeByID(ctx context.Context, id uuid.UUID, revokedAt time.Time) error
	RevokeFamily(ctx context.Context, familyID uuid.UUID, revokedAt time.Time) error
	RevokeFamilyByHashForUser(ctx context.Context, userID uuid.UUID, tokenHash string, revokedAt time.Time) error
	RevokeAllForUser(ctx context.Context, userID uuid.UUID, revokedAt time.Time) error
}

// PasswordHasher defines Argon2id password operations consumed by AuthService.
type PasswordHasher interface {
	Hash(password string) (string, error)
	Verify(password, encodedHash string) (bool, error)
	DummyVerify(password string)
}

// AccessTokenIssuer signs short-lived JWT access tokens.
type AccessTokenIssuer interface {
	IssueAccessToken(userID uuid.UUID) (token string, expiresIn int64, err error)
}

// RefreshTokenCodec generates and hashes opaque refresh tokens.
type RefreshTokenCodec interface {
	Generate() (raw string, hash string, err error)
	Hash(raw string) string
}

// AuthServiceDeps groups dependencies for NewAuthService.
type AuthServiceDeps struct {
	TxMgr         TxManager
	Users         UserRepository
	RefreshTokens RefreshTokenRepository
	Hasher        PasswordHasher
	JWTIssuer     AccessTokenIssuer
	RefreshCodec  RefreshTokenCodec
	Clock         Clock
	RefreshTTL    time.Duration
}

// AuthService implements user registration, login, token rotation, logout, and profile lookup.
type AuthService struct {
	txMgr        TxManager
	users        UserRepository
	tokens       RefreshTokenRepository
	hasher       PasswordHasher
	jwtIssuer    AccessTokenIssuer
	refreshCodec RefreshTokenCodec
	clock        Clock
	refreshTTL   time.Duration
}

// NewAuthService constructs an AuthService with explicit dependencies.
func NewAuthService(deps AuthServiceDeps) *AuthService {
	return &AuthService{
		txMgr:        deps.TxMgr,
		users:        deps.Users,
		tokens:       deps.RefreshTokens,
		hasher:       deps.Hasher,
		jwtIssuer:    deps.JWTIssuer,
		refreshCodec: deps.RefreshCodec,
		clock:        deps.Clock,
		refreshTTL:   deps.RefreshTTL,
	}
}

// RegisterInput carries validated-at-service registration fields.
type RegisterInput struct {
	Email     string
	Password  string
	Name      string
	UserAgent string
}

// LoginInput carries credentials for password authentication.
type LoginInput struct {
	Email     string
	Password  string
	UserAgent string
}

// RefreshInput carries an opaque refresh token for rotation.
type RefreshInput struct {
	RefreshToken string
	UserAgent    string
}

// UpdateProfileInput carries mutable user profile fields for PATCH /api/v1/me.
type UpdateProfileInput struct {
	Name string
}

// ChangePasswordInput carries current and replacement passwords for POST /api/v1/me/password.
type ChangePasswordInput struct {
	CurrentPassword string
	NewPassword     string
}

// Register creates a new user account and issues an initial access + refresh token pair atomically.
func (s *AuthService) Register(ctx context.Context, in RegisterInput) (entity.AuthResult, error) {
	email := normalizeEmail(in.Email)
	name := strings.TrimSpace(in.Name)

	var issues []apperror.FieldIssue
	if !isValidEmail(email) {
		issues = append(issues, apperror.FieldIssue{Field: "email", Issue: "must be a valid email address"})
	}
	if utf8.RuneCountInString(in.Password) < minPasswordRunes {
		issues = append(issues, apperror.FieldIssue{Field: "password", Issue: fmt.Sprintf("must be at least %d characters", minPasswordRunes)})
	} else if len(in.Password) > maxPasswordBytes {
		issues = append(issues, apperror.FieldIssue{Field: "password", Issue: fmt.Sprintf("must not exceed %d bytes", maxPasswordBytes)})
	}
	if name == "" {
		issues = append(issues, apperror.FieldIssue{Field: "name", Issue: "is required"})
	} else if utf8.RuneCountInString(name) > maxNameRunes {
		issues = append(issues, apperror.FieldIssue{Field: "name", Issue: fmt.Sprintf("must not exceed %d characters", maxNameRunes)})
	}
	if len(issues) > 0 {
		return entity.AuthResult{}, apperror.Validation("Invalid registration request", issues...)
	}

	pwHash, err := s.hasher.Hash(in.Password)
	if err != nil {
		return entity.AuthResult{}, apperror.Internal(fmt.Errorf("hash password: %w", err))
	}

	now := s.clock.Now().UTC()
	userID := newID()
	familyID := newID()
	tokenID := newID()

	rawRefresh, refreshHash, err := s.refreshCodec.Generate()
	if err != nil {
		return entity.AuthResult{}, apperror.Internal(fmt.Errorf("generate refresh token: %w", err))
	}

	userAgent := sanitizeUserAgent(in.UserAgent)
	var createdUser entity.User

	err = s.txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		u, createErr := s.users.Create(txCtx, entity.User{
			ID:           userID,
			Email:        email,
			PasswordHash: pwHash,
			Name:         name,
			CreatedAt:    now,
			UpdatedAt:    now,
		})
		if createErr != nil {
			if errors.Is(createErr, entity.ErrConflict) {
				return apperror.Conflict("Email is already registered")
			}
			return apperror.Internal(createErr)
		}
		createdUser = u

		if _, tokErr := s.tokens.Create(txCtx, entity.RefreshToken{
			ID:        tokenID,
			UserID:    createdUser.ID,
			TokenHash: refreshHash,
			FamilyID:  familyID,
			ExpiresAt: now.Add(s.refreshTTL),
			UserAgent: userAgent,
			CreatedAt: now,
		}); tokErr != nil {
			return apperror.Internal(tokErr)
		}
		return nil
	})
	if err != nil {
		return entity.AuthResult{}, err
	}

	accessTok, expiresIn, err := s.jwtIssuer.IssueAccessToken(createdUser.ID)
	if err != nil {
		return entity.AuthResult{}, apperror.Internal(fmt.Errorf("issue access token: %w", err))
	}

	return entity.AuthResult{
		User: createdUser,
		Tokens: entity.TokenPair{
			AccessToken:  accessTok,
			RefreshToken: rawRefresh,
			ExpiresIn:    expiresIn,
		},
	}, nil
}

// Login authenticates a user by email and password and issues a new token family.
func (s *AuthService) Login(ctx context.Context, in LoginInput) (entity.AuthResult, error) {
	email := normalizeEmail(in.Email)
	var issues []apperror.FieldIssue
	if !isValidEmail(email) {
		issues = append(issues, apperror.FieldIssue{Field: "email", Issue: "must be a valid email address"})
	}
	if in.Password == "" {
		issues = append(issues, apperror.FieldIssue{Field: "password", Issue: "is required"})
	} else if len(in.Password) > maxPasswordBytes {
		issues = append(issues, apperror.FieldIssue{Field: "password", Issue: fmt.Sprintf("must not exceed %d bytes", maxPasswordBytes)})
	}
	if len(issues) > 0 {
		return entity.AuthResult{}, apperror.Validation("Invalid login request", issues...)
	}

	user, err := s.users.GetByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, entity.ErrNotFound) {
			s.hasher.DummyVerify(in.Password)
			return entity.AuthResult{}, apperror.Unauthenticated("Invalid email or password")
		}
		return entity.AuthResult{}, apperror.Internal(err)
	}

	ok, err := s.hasher.Verify(in.Password, user.PasswordHash)
	if err != nil {
		return entity.AuthResult{}, apperror.Internal(fmt.Errorf("verify password: %w", err))
	}
	if !ok {
		return entity.AuthResult{}, apperror.Unauthenticated("Invalid email or password")
	}

	now := s.clock.Now().UTC()
	rawRefresh, refreshHash, err := s.refreshCodec.Generate()
	if err != nil {
		return entity.AuthResult{}, apperror.Internal(fmt.Errorf("generate refresh token: %w", err))
	}

	if _, err := s.tokens.Create(ctx, entity.RefreshToken{
		ID:        newID(),
		UserID:    user.ID,
		TokenHash: refreshHash,
		FamilyID:  newID(),
		ExpiresAt: now.Add(s.refreshTTL),
		UserAgent: sanitizeUserAgent(in.UserAgent),
		CreatedAt: now,
	}); err != nil {
		return entity.AuthResult{}, apperror.Internal(err)
	}

	accessTok, expiresIn, err := s.jwtIssuer.IssueAccessToken(user.ID)
	if err != nil {
		return entity.AuthResult{}, apperror.Internal(fmt.Errorf("issue access token: %w", err))
	}

	return entity.AuthResult{
		User: user,
		Tokens: entity.TokenPair{
			AccessToken:  accessTok,
			RefreshToken: rawRefresh,
			ExpiresIn:    expiresIn,
		},
	}, nil
}

// Refresh rotates an active refresh token or revokes its entire family if token reuse is detected.
func (s *AuthService) Refresh(ctx context.Context, in RefreshInput) (entity.TokenPair, error) {
	raw := strings.TrimSpace(in.RefreshToken)
	if raw == "" {
		return entity.TokenPair{}, apperror.Validation(
			"Invalid refresh request",
			apperror.FieldIssue{Field: "refresh_token", Issue: "is required"},
		)
	}

	now := s.clock.Now().UTC()
	hash := s.refreshCodec.Hash(raw)

	var (
		userID     uuid.UUID
		rawNextTok string
		reused     bool
	)

	err := s.txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		stored, getErr := s.tokens.GetByHashForUpdate(txCtx, hash)
		if getErr != nil {
			if errors.Is(getErr, entity.ErrNotFound) {
				return apperror.Unauthenticated("Invalid refresh token")
			}
			return apperror.Internal(getErr)
		}

		// Reuse detection: commit revocation of the entire rotation family before returning 401.
		if stored.RevokedAt != nil {
			if revErr := s.tokens.RevokeFamily(txCtx, stored.FamilyID, now); revErr != nil {
				return apperror.Internal(revErr)
			}
			reused = true
			return nil
		}

		if !now.Before(stored.ExpiresAt) {
			return apperror.Unauthenticated("Refresh token has expired")
		}

		if _, userErr := s.users.GetByID(txCtx, stored.UserID); userErr != nil {
			if errors.Is(userErr, entity.ErrNotFound) {
				return apperror.Unauthenticated("User account is inactive")
			}
			return apperror.Internal(userErr)
		}

		if revErr := s.tokens.RevokeByID(txCtx, stored.ID, now); revErr != nil {
			return apperror.Internal(revErr)
		}

		nextRaw, nextHash, genErr := s.refreshCodec.Generate()
		if genErr != nil {
			return apperror.Internal(fmt.Errorf("generate rotated refresh token: %w", genErr))
		}

		if _, createErr := s.tokens.Create(txCtx, entity.RefreshToken{
			ID:        newID(),
			UserID:    stored.UserID,
			TokenHash: nextHash,
			FamilyID:  stored.FamilyID,
			ExpiresAt: now.Add(s.refreshTTL),
			UserAgent: sanitizeUserAgent(in.UserAgent),
			CreatedAt: now,
		}); createErr != nil {
			return apperror.Internal(createErr)
		}

		userID = stored.UserID
		rawNextTok = nextRaw
		return nil
	})
	if err != nil {
		return entity.TokenPair{}, err
	}

	if reused {
		return entity.TokenPair{}, apperror.Unauthenticated("Refresh token reuse detected; session revoked")
	}

	accessTok, expiresIn, err := s.jwtIssuer.IssueAccessToken(userID)
	if err != nil {
		return entity.TokenPair{}, apperror.Internal(fmt.Errorf("issue access token: %w", err))
	}

	return entity.TokenPair{
		AccessToken:  accessTok,
		RefreshToken: rawNextTok,
		ExpiresIn:    expiresIn,
	}, nil
}

// Logout revokes the specified refresh token family belonging to userID, or all sessions of userID if rawRefreshToken is empty.
func (s *AuthService) Logout(ctx context.Context, userID uuid.UUID, rawRefreshToken string) error {
	if userID == uuid.Nil {
		return apperror.Unauthenticated("Authentication required")
	}

	now := s.clock.Now().UTC()
	trimmed := strings.TrimSpace(rawRefreshToken)
	if trimmed == "" {
		if err := s.tokens.RevokeAllForUser(ctx, userID, now); err != nil {
			return apperror.Internal(err)
		}
		return nil
	}

	if err := s.tokens.RevokeFamilyByHashForUser(ctx, userID, s.refreshCodec.Hash(trimmed), now); err != nil {
		return apperror.Internal(err)
	}
	return nil
}

// GetCurrentUser returns the profile of the authenticated user.
func (s *AuthService) GetCurrentUser(ctx context.Context, userID uuid.UUID) (entity.User, error) {
	if userID == uuid.Nil {
		return entity.User{}, apperror.Unauthenticated("Authentication required")
	}

	user, err := s.users.GetByID(ctx, userID)
	if err != nil {
		if errors.Is(err, entity.ErrNotFound) {
			return entity.User{}, apperror.NotFound("User not found")
		}
		return entity.User{}, apperror.Internal(err)
	}
	return user, nil
}

// UpdateProfile updates mutable profile fields (currently display name) of the authenticated user.
func (s *AuthService) UpdateProfile(ctx context.Context, userID uuid.UUID, in UpdateProfileInput) (entity.User, error) {
	if userID == uuid.Nil {
		return entity.User{}, apperror.Unauthenticated("Authentication required")
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		return entity.User{}, apperror.Validation(
			"Invalid profile update request",
			apperror.FieldIssue{Field: "name", Issue: "is required"},
		)
	}
	if utf8.RuneCountInString(name) > maxNameRunes {
		return entity.User{}, apperror.Validation(
			"Invalid profile update request",
			apperror.FieldIssue{Field: "name", Issue: fmt.Sprintf("must not exceed %d characters", maxNameRunes)},
		)
	}

	updated, err := s.users.UpdateName(ctx, userID, name, s.clock.Now().UTC())
	if err != nil {
		if errors.Is(err, entity.ErrNotFound) {
			return entity.User{}, apperror.NotFound("User not found")
		}
		return entity.User{}, apperror.Internal(err)
	}
	return updated, nil
}

// ChangePassword verifies current_password, replaces the password hash, and revokes all refresh token sessions atomically.
func (s *AuthService) ChangePassword(ctx context.Context, userID uuid.UUID, in ChangePasswordInput) error {
	if userID == uuid.Nil {
		return apperror.Unauthenticated("Authentication required")
	}

	var issues []apperror.FieldIssue
	if in.CurrentPassword == "" {
		issues = append(issues, apperror.FieldIssue{Field: "current_password", Issue: "is required"})
	} else if len(in.CurrentPassword) > maxPasswordBytes {
		issues = append(issues, apperror.FieldIssue{Field: "current_password", Issue: fmt.Sprintf("must not exceed %d bytes", maxPasswordBytes)})
	}
	if utf8.RuneCountInString(in.NewPassword) < minPasswordRunes {
		issues = append(issues, apperror.FieldIssue{Field: "new_password", Issue: fmt.Sprintf("must be at least %d characters", minPasswordRunes)})
	} else if len(in.NewPassword) > maxPasswordBytes {
		issues = append(issues, apperror.FieldIssue{Field: "new_password", Issue: fmt.Sprintf("must not exceed %d bytes", maxPasswordBytes)})
	} else if in.CurrentPassword != "" && in.NewPassword == in.CurrentPassword {
		issues = append(issues, apperror.FieldIssue{Field: "new_password", Issue: "must be different from current_password"})
	}
	if len(issues) > 0 {
		return apperror.Validation("Invalid password change request", issues...)
	}

	user, err := s.users.GetByID(ctx, userID)
	if err != nil {
		if errors.Is(err, entity.ErrNotFound) {
			return apperror.NotFound("User not found")
		}
		return apperror.Internal(err)
	}

	ok, err := s.hasher.Verify(in.CurrentPassword, user.PasswordHash)
	if err != nil {
		return apperror.Internal(fmt.Errorf("verify password: %w", err))
	}
	if !ok {
		return apperror.Unauthenticated("Current password is incorrect")
	}

	newHash, err := s.hasher.Hash(in.NewPassword)
	if err != nil {
		return apperror.Internal(fmt.Errorf("hash password: %w", err))
	}

	now := s.clock.Now().UTC()
	return s.txMgr.WithinTx(ctx, func(txCtx context.Context) error {
		if err := s.users.UpdatePasswordHash(txCtx, userID, newHash, now); err != nil {
			if errors.Is(err, entity.ErrNotFound) {
				return apperror.NotFound("User not found")
			}
			return apperror.Internal(err)
		}
		if err := s.tokens.RevokeAllForUser(txCtx, userID, now); err != nil {
			return apperror.Internal(err)
		}
		return nil
	})
}

func normalizeEmail(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func isValidEmail(email string) bool {
	if email == "" || len(email) > 254 {
		return false
	}
	addr, err := mail.ParseAddress(email)
	return err == nil && strings.EqualFold(addr.Address, email)
}

func sanitizeUserAgent(ua string) *string {
	trimmed := strings.TrimSpace(ua)
	if trimmed == "" {
		return nil
	}
	if len(trimmed) > maxUserAgentLen {
		trimmed = trimmed[:maxUserAgentLen]
	}
	return &trimmed
}

func newID() uuid.UUID {
	if id, err := uuid.NewV7(); err == nil {
		return id
	}
	return uuid.New()
}
