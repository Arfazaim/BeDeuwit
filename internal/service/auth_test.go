package service_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/auth"
	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/service"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type noopTxMgr struct{}

func (noopTxMgr) WithinTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return fn(ctx)
}

type memUserRepo struct {
	mu   sync.Mutex
	byID map[uuid.UUID]entity.User
}

func newMemUserRepo() *memUserRepo {
	return &memUserRepo{byID: make(map[uuid.UUID]entity.User)}
}

func (r *memUserRepo) Create(_ context.Context, user entity.User) (entity.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.byID {
		if strings.EqualFold(existing.Email, user.Email) {
			return entity.User{}, entity.ErrConflict
		}
	}
	r.byID[user.ID] = user
	return user, nil
}

func (r *memUserRepo) GetByEmail(_ context.Context, email string) (entity.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, u := range r.byID {
		if strings.EqualFold(u.Email, email) && u.DeletedAt == nil {
			return u, nil
		}
	}
	return entity.User{}, entity.ErrNotFound
}

func (r *memUserRepo) GetByID(_ context.Context, id uuid.UUID) (entity.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.byID[id]
	if !ok || u.DeletedAt != nil {
		return entity.User{}, entity.ErrNotFound
	}
	return u, nil
}

func (r *memUserRepo) UpdateName(_ context.Context, id uuid.UUID, name string, updatedAt time.Time) (entity.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.byID[id]
	if !ok || u.DeletedAt != nil {
		return entity.User{}, entity.ErrNotFound
	}
	u.Name = name
	u.UpdatedAt = updatedAt
	r.byID[id] = u
	return u, nil
}

func (r *memUserRepo) UpdatePasswordHash(_ context.Context, id uuid.UUID, passwordHash string, updatedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.byID[id]
	if !ok || u.DeletedAt != nil {
		return entity.ErrNotFound
	}
	u.PasswordHash = passwordHash
	u.UpdatedAt = updatedAt
	r.byID[id] = u
	return nil
}

func (r *memUserRepo) softDelete(id uuid.UUID, ts time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if u, ok := r.byID[id]; ok {
		u.DeletedAt = &ts
		r.byID[id] = u
	}
}

type memRefreshRepo struct {
	mu   sync.Mutex
	byID map[uuid.UUID]entity.RefreshToken
}

func newMemRefreshRepo() *memRefreshRepo {
	return &memRefreshRepo{byID: make(map[uuid.UUID]entity.RefreshToken)}
}

func (r *memRefreshRepo) Create(_ context.Context, tok entity.RefreshToken) (entity.RefreshToken, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.byID {
		if existing.TokenHash == tok.TokenHash {
			return entity.RefreshToken{}, entity.ErrConflict
		}
	}
	r.byID[tok.ID] = tok
	return tok, nil
}

func (r *memRefreshRepo) GetByHashForUpdate(_ context.Context, tokenHash string) (entity.RefreshToken, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, tok := range r.byID {
		if tok.TokenHash == tokenHash {
			return tok, nil
		}
	}
	return entity.RefreshToken{}, entity.ErrNotFound
}

func (r *memRefreshRepo) RevokeByID(_ context.Context, id uuid.UUID, revokedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if tok, ok := r.byID[id]; ok && tok.RevokedAt == nil {
		ts := revokedAt
		tok.RevokedAt = &ts
		r.byID[id] = tok
	}
	return nil
}

func (r *memRefreshRepo) RevokeFamily(_ context.Context, familyID uuid.UUID, revokedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, tok := range r.byID {
		if tok.FamilyID == familyID && tok.RevokedAt == nil {
			ts := revokedAt
			tok.RevokedAt = &ts
			r.byID[id] = tok
		}
	}
	return nil
}

func (r *memRefreshRepo) RevokeFamilyByHashForUser(_ context.Context, userID uuid.UUID, tokenHash string, revokedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var targetFamily uuid.UUID
	for _, tok := range r.byID {
		if tok.TokenHash == tokenHash && tok.UserID == userID {
			targetFamily = tok.FamilyID
			break
		}
	}
	if targetFamily == uuid.Nil {
		return nil
	}
	for id, tok := range r.byID {
		if tok.UserID == userID && tok.FamilyID == targetFamily && tok.RevokedAt == nil {
			ts := revokedAt
			tok.RevokedAt = &ts
			r.byID[id] = tok
		}
	}
	return nil
}

func (r *memRefreshRepo) RevokeAllForUser(_ context.Context, userID uuid.UUID, revokedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, tok := range r.byID {
		if tok.UserID == userID && tok.RevokedAt == nil {
			ts := revokedAt
			tok.RevokedAt = &ts
			r.byID[id] = tok
		}
	}
	return nil
}

type testAuthHarness struct {
	svc    *service.AuthService
	users  *memUserRepo
	tokens *memRefreshRepo
	clock  *fakeClock
}

func newTestAuthHarness(t *testing.T) *testAuthHarness {
	t.Helper()

	clk := &fakeClock{now: time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC)}
	hasher, err := auth.NewPasswordHasher()
	require.NoError(t, err)

	jwtMgr, err := auth.NewJWTManager("unit-test-secret-32-bytes-minimum!", 15*time.Minute, clk.Now)
	require.NoError(t, err)

	users := newMemUserRepo()
	tokens := newMemRefreshRepo()

	svc := service.NewAuthService(service.AuthServiceDeps{
		TxMgr:         noopTxMgr{},
		Users:         users,
		RefreshTokens: tokens,
		Hasher:        hasher,
		JWTIssuer:     jwtMgr,
		RefreshCodec:  auth.NewRefreshTokenManager(),
		Clock:         clk,
		RefreshTTL:    720 * time.Hour,
	})

	return &testAuthHarness{
		svc:    svc,
		users:  users,
		tokens: tokens,
		clock:  clk,
	}
}

func requireAppErrorCode(t *testing.T, err error, want apperror.Code) {
	t.Helper()
	require.Error(t, err)
	var appErr *apperror.Error
	require.True(t, errors.As(err, &appErr), "expected *apperror.Error, got %T: %v", err, err)
	require.Equal(t, want, appErr.Code)
}

func TestAuthService_RegisterAndLogin(t *testing.T) {
	t.Parallel()
	h := newTestAuthHarness(t)
	ctx := t.Context()

	res, err := h.svc.Register(ctx, service.RegisterInput{
		Email:     "  Budi@Example.com ",
		Password:  "rahasia123",
		Name:      " Budi Santoso ",
		UserAgent: "Flutter/3.27",
	})
	require.NoError(t, err)
	require.Equal(t, "budi@example.com", res.User.Email)
	require.Equal(t, "Budi Santoso", res.User.Name)
	require.NotEmpty(t, res.Tokens.AccessToken)
	require.NotEmpty(t, res.Tokens.RefreshToken)
	require.Equal(t, int64(900), res.Tokens.ExpiresIn)

	t.Run("duplicate email returns CONFLICT", func(t *testing.T) {
		_, err := h.svc.Register(ctx, service.RegisterInput{
			Email:    "BUDI@example.com",
			Password: "password123",
			Name:     "Another Budi",
		})
		requireAppErrorCode(t, err, apperror.CodeConflict)
	})

	t.Run("validation rejects short password, invalid email, and empty name", func(t *testing.T) {
		_, err := h.svc.Register(ctx, service.RegisterInput{
			Email:    "not-an-email",
			Password: "short",
			Name:     "   ",
		})
		requireAppErrorCode(t, err, apperror.CodeValidation)
	})

	t.Run("login succeeds with case-insensitive email and fails uniformly on bad credentials", func(t *testing.T) {
		loginRes, err := h.svc.Login(ctx, service.LoginInput{
			Email:    "BUDI@EXAMPLE.COM",
			Password: "rahasia123",
		})
		require.NoError(t, err)
		require.Equal(t, res.User.ID, loginRes.User.ID)

		_, errWrongPw := h.svc.Login(ctx, service.LoginInput{
			Email:    "budi@example.com",
			Password: "wrong-password",
		})
		requireAppErrorCode(t, errWrongPw, apperror.CodeUnauthenticated)

		_, errUnknownEmail := h.svc.Login(ctx, service.LoginInput{
			Email:    "nobody@example.com",
			Password: "wrong-password",
		})
		requireAppErrorCode(t, errUnknownEmail, apperror.CodeUnauthenticated)
		require.Equal(t, errWrongPw.Error(), errUnknownEmail.Error(), "error message must not reveal user existence")
	})
}

func TestAuthService_RefreshRotationAndReuseDetection(t *testing.T) {
	t.Parallel()
	h := newTestAuthHarness(t)
	ctx := t.Context()

	reg, err := h.svc.Register(ctx, service.RegisterInput{
		Email:    "rina@example.com",
		Password: "strongpassword1",
		Name:     "Rina",
	})
	require.NoError(t, err)

	tok1 := reg.Tokens.RefreshToken

	// Normal rotation: tok1 -> tok2
	h.clock.Advance(5 * time.Minute)
	rotated, err := h.svc.Refresh(ctx, service.RefreshInput{RefreshToken: tok1})
	require.NoError(t, err)
	require.NotEmpty(t, rotated.RefreshToken)
	require.NotEqual(t, tok1, rotated.RefreshToken)

	tok2 := rotated.RefreshToken

	// Attacker or stale client replays already-rotated tok1 -> reuse detected!
	h.clock.Advance(time.Minute)
	_, err = h.svc.Refresh(ctx, service.RefreshInput{RefreshToken: tok1})
	requireAppErrorCode(t, err, apperror.CodeUnauthenticated)

	// Because the entire rotation family was revoked on reuse, tok2 MUST ALSO be rejected now!
	_, err = h.svc.Refresh(ctx, service.RefreshInput{RefreshToken: tok2})
	requireAppErrorCode(t, err, apperror.CodeUnauthenticated)
}

func TestAuthService_RefreshExpiredToken(t *testing.T) {
	t.Parallel()
	h := newTestAuthHarness(t)
	ctx := t.Context()

	reg, err := h.svc.Register(ctx, service.RegisterInput{
		Email:    "andi@example.com",
		Password: "strongpassword1",
		Name:     "Andi",
	})
	require.NoError(t, err)

	h.clock.Advance(721 * time.Hour)
	_, err = h.svc.Refresh(ctx, service.RefreshInput{RefreshToken: reg.Tokens.RefreshToken})
	requireAppErrorCode(t, err, apperror.CodeUnauthenticated)
}

func TestAuthService_LogoutAndUserIsolation(t *testing.T) {
	t.Parallel()
	h := newTestAuthHarness(t)
	ctx := t.Context()

	userA, err := h.svc.Register(ctx, service.RegisterInput{
		Email:    "usera@example.com",
		Password: "password-user-a",
		Name:     "User A",
	})
	require.NoError(t, err)

	userB, err := h.svc.Register(ctx, service.RegisterInput{
		Email:    "userb@example.com",
		Password: "password-user-b",
		Name:     "User B",
	})
	require.NoError(t, err)

	// User A attempts to revoke User B's refresh token via Logout.
	err = h.svc.Logout(ctx, userA.User.ID, userB.Tokens.RefreshToken)
	require.NoError(t, err)

	// User B's refresh token must still work (isolated by user_id).
	rotatedB, err := h.svc.Refresh(ctx, service.RefreshInput{RefreshToken: userB.Tokens.RefreshToken})
	require.NoError(t, err)
	require.NotEmpty(t, rotatedB.RefreshToken)

	// User A logs out all own sessions (empty refresh_token) -> User A's token revoked, User B unaffected.
	err = h.svc.Logout(ctx, userA.User.ID, "")
	require.NoError(t, err)

	_, err = h.svc.Refresh(ctx, service.RefreshInput{RefreshToken: userA.Tokens.RefreshToken})
	requireAppErrorCode(t, err, apperror.CodeUnauthenticated)

	_, err = h.svc.Refresh(ctx, service.RefreshInput{RefreshToken: rotatedB.RefreshToken})
	require.NoError(t, err)

	// /me returns User A's own profile and 404 after soft delete.
	meA, err := h.svc.GetCurrentUser(ctx, userA.User.ID)
	require.NoError(t, err)
	require.Equal(t, userA.User.Email, meA.Email)

	h.users.softDelete(userA.User.ID, h.clock.Now())
	_, err = h.svc.GetCurrentUser(ctx, userA.User.ID)
	requireAppErrorCode(t, err, apperror.CodeNotFound)
}

func TestAuthService_EdgeCasesAndValidationBranches(t *testing.T) {
	t.Parallel()
	h := newTestAuthHarness(t)
	ctx := t.Context()

	t.Run("nil userID rejected by Logout and GetCurrentUser", func(t *testing.T) {
		requireAppErrorCode(t, h.svc.Logout(ctx, uuid.Nil, "tok"), apperror.CodeUnauthenticated)
		_, err := h.svc.GetCurrentUser(ctx, uuid.Nil)
		requireAppErrorCode(t, err, apperror.CodeUnauthenticated)
	})

	t.Run("oversized password and invalid login inputs return VALIDATION_ERROR", func(t *testing.T) {
		tooLong := strings.Repeat("a", 130)
		_, err := h.svc.Register(ctx, service.RegisterInput{
			Email:    "valid@example.com",
			Password: tooLong,
			Name:     strings.Repeat("n", 105),
		})
		requireAppErrorCode(t, err, apperror.CodeValidation)

		_, err = h.svc.Login(ctx, service.LoginInput{
			Email:    "bad-email",
			Password: "",
		})
		requireAppErrorCode(t, err, apperror.CodeValidation)

		_, err = h.svc.Login(ctx, service.LoginInput{
			Email:    "valid@example.com",
			Password: tooLong,
		})
		requireAppErrorCode(t, err, apperror.CodeValidation)
	})

	t.Run("refresh rejects empty or unknown token and soft-deleted user", func(t *testing.T) {
		_, err := h.svc.Refresh(ctx, service.RefreshInput{RefreshToken: "   "})
		requireAppErrorCode(t, err, apperror.CodeValidation)

		_, err = h.svc.Refresh(ctx, service.RefreshInput{RefreshToken: "non-existent-token"})
		requireAppErrorCode(t, err, apperror.CodeUnauthenticated)

		reg, err := h.svc.Register(ctx, service.RegisterInput{
			Email:     "deleted@example.com",
			Password:  "validpass123",
			Name:      "Deleted User",
			UserAgent: strings.Repeat("u", 600),
		})
		require.NoError(t, err)

		h.users.softDelete(reg.User.ID, h.clock.Now())
		_, err = h.svc.Refresh(ctx, service.RefreshInput{RefreshToken: reg.Tokens.RefreshToken})
		requireAppErrorCode(t, err, apperror.CodeUnauthenticated)
	})

	t.Run("single-family logout preserves other device session of same user", func(t *testing.T) {
		dev1, err := h.svc.Register(ctx, service.RegisterInput{
			Email:    "multi@example.com",
			Password: "validpass123",
			Name:     "Multi Device",
		})
		require.NoError(t, err)

		dev2, err := h.svc.Login(ctx, service.LoginInput{
			Email:    "multi@example.com",
			Password: "validpass123",
		})
		require.NoError(t, err)

		require.NoError(t, h.svc.Logout(ctx, dev1.User.ID, dev1.Tokens.RefreshToken))

		_, err = h.svc.Refresh(ctx, service.RefreshInput{RefreshToken: dev1.Tokens.RefreshToken})
		requireAppErrorCode(t, err, apperror.CodeUnauthenticated)

		_, err = h.svc.Refresh(ctx, service.RefreshInput{RefreshToken: dev2.Tokens.RefreshToken})
		require.NoError(t, err)
	})
}

func TestAuthService_UpdateProfileAndChangePassword(t *testing.T) {
	t.Parallel()
	h := newTestAuthHarness(t)
	ctx := t.Context()

	reg, err := h.svc.Register(ctx, service.RegisterInput{
		Email:    "sari@example.com",
		Password: "oldpassword1",
		Name:     "Sari",
	})
	require.NoError(t, err)

	// UpdateProfile trims and updates name, rejects empty/nil user
	requireAppErrorCode(t, func() error {
		_, e := h.svc.UpdateProfile(ctx, uuid.Nil, service.UpdateProfileInput{Name: "X"})
		return e
	}(), apperror.CodeUnauthenticated)

	_, err = h.svc.UpdateProfile(ctx, reg.User.ID, service.UpdateProfileInput{Name: "   "})
	requireAppErrorCode(t, err, apperror.CodeValidation)

	updated, err := h.svc.UpdateProfile(ctx, reg.User.ID, service.UpdateProfileInput{Name: "  Sari Wijaya  "})
	require.NoError(t, err)
	require.Equal(t, "Sari Wijaya", updated.Name)

	// ChangePassword rejects wrong current password, same password, and short password
	requireAppErrorCode(t, h.svc.ChangePassword(ctx, reg.User.ID, service.ChangePasswordInput{
		CurrentPassword: "wrongpassword",
		NewPassword:     "newpassword1",
	}), apperror.CodeUnauthenticated)

	requireAppErrorCode(t, h.svc.ChangePassword(ctx, reg.User.ID, service.ChangePasswordInput{
		CurrentPassword: "oldpassword1",
		NewPassword:     "oldpassword1",
	}), apperror.CodeValidation)

	requireAppErrorCode(t, h.svc.ChangePassword(ctx, reg.User.ID, service.ChangePasswordInput{
		CurrentPassword: "oldpassword1",
		NewPassword:     "short",
	}), apperror.CodeValidation)

	// Valid password change updates credentials and revokes all refresh tokens
	require.NoError(t, h.svc.ChangePassword(ctx, reg.User.ID, service.ChangePasswordInput{
		CurrentPassword: "oldpassword1",
		NewPassword:     "newpassword1",
	}))

	_, err = h.svc.Refresh(ctx, service.RefreshInput{RefreshToken: reg.Tokens.RefreshToken})
	requireAppErrorCode(t, err, apperror.CodeUnauthenticated)

	_, err = h.svc.Login(ctx, service.LoginInput{Email: "sari@example.com", Password: "oldpassword1"})
	requireAppErrorCode(t, err, apperror.CodeUnauthenticated)

	loginNew, err := h.svc.Login(ctx, service.LoginInput{Email: "sari@example.com", Password: "newpassword1"})
	require.NoError(t, err)
	require.Equal(t, "Sari Wijaya", loginNew.User.Name)
}
