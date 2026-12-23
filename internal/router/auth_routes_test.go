package router_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/ilota/beduwit-api/internal/auth"
	"github.com/ilota/beduwit-api/internal/dto"
	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/handler"
	"github.com/ilota/beduwit-api/internal/middleware"
	"github.com/ilota/beduwit-api/internal/router"
	"github.com/ilota/beduwit-api/internal/service"
)

type stubTxMgr struct{}

func (stubTxMgr) WithinTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return fn(ctx)
}

type stubClock struct{ now time.Time }

func (c *stubClock) Now() time.Time { return c.now }

type stubUsers struct {
	mu   sync.Mutex
	rows map[uuid.UUID]entity.User
}

func (s *stubUsers) Create(_ context.Context, u entity.User) (entity.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ex := range s.rows {
		if strings.EqualFold(ex.Email, u.Email) {
			return entity.User{}, entity.ErrConflict
		}
	}
	s.rows[u.ID] = u
	return u, nil
}

func (s *stubUsers) GetByEmail(_ context.Context, email string) (entity.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range s.rows {
		if strings.EqualFold(u.Email, email) && u.DeletedAt == nil {
			return u, nil
		}
	}
	return entity.User{}, entity.ErrNotFound
}

func (s *stubUsers) GetByID(_ context.Context, id uuid.UUID) (entity.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.rows[id]
	if !ok || u.DeletedAt != nil {
		return entity.User{}, entity.ErrNotFound
	}
	return u, nil
}

func (s *stubUsers) UpdateName(_ context.Context, id uuid.UUID, name string, updatedAt time.Time) (entity.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.rows[id]
	if !ok || u.DeletedAt != nil {
		return entity.User{}, entity.ErrNotFound
	}
	u.Name = name
	u.UpdatedAt = updatedAt
	s.rows[id] = u
	return u, nil
}

func (s *stubUsers) UpdatePasswordHash(_ context.Context, id uuid.UUID, passwordHash string, updatedAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.rows[id]
	if !ok || u.DeletedAt != nil {
		return entity.ErrNotFound
	}
	u.PasswordHash = passwordHash
	u.UpdatedAt = updatedAt
	s.rows[id] = u
	return nil
}

type stubRefresh struct {
	mu   sync.Mutex
	rows map[uuid.UUID]entity.RefreshToken
}

func (s *stubRefresh) Create(_ context.Context, tok entity.RefreshToken) (entity.RefreshToken, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows[tok.ID] = tok
	return tok, nil
}

func (s *stubRefresh) GetByHashForUpdate(_ context.Context, hash string) (entity.RefreshToken, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, tok := range s.rows {
		if tok.TokenHash == hash {
			return tok, nil
		}
	}
	return entity.RefreshToken{}, entity.ErrNotFound
}

func (s *stubRefresh) RevokeByID(_ context.Context, id uuid.UUID, ts time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if tok, ok := s.rows[id]; ok && tok.RevokedAt == nil {
		tok.RevokedAt = &ts
		s.rows[id] = tok
	}
	return nil
}

func (s *stubRefresh) RevokeFamily(_ context.Context, familyID uuid.UUID, ts time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, tok := range s.rows {
		if tok.FamilyID == familyID && tok.RevokedAt == nil {
			tok.RevokedAt = &ts
			s.rows[id] = tok
		}
	}
	return nil
}

func (s *stubRefresh) RevokeFamilyByHashForUser(_ context.Context, userID uuid.UUID, hash string, ts time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var fam uuid.UUID
	for _, tok := range s.rows {
		if tok.TokenHash == hash && tok.UserID == userID {
			fam = tok.FamilyID
			break
		}
	}
	if fam == uuid.Nil {
		return nil
	}
	for id, tok := range s.rows {
		if tok.UserID == userID && tok.FamilyID == fam && tok.RevokedAt == nil {
			tok.RevokedAt = &ts
			s.rows[id] = tok
		}
	}
	return nil
}

func (s *stubRefresh) RevokeAllForUser(_ context.Context, userID uuid.UUID, ts time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, tok := range s.rows {
		if tok.UserID == userID && tok.RevokedAt == nil {
			tok.RevokedAt = &ts
			s.rows[id] = tok
		}
	}
	return nil
}

func newAuthTestServer(t *testing.T, ipLimit, emailLimit int) http.Handler {
	t.Helper()

	clk := &stubClock{now: time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC)}
	hasher, err := auth.NewPasswordHasher()
	require.NoError(t, err)

	jwtMgr, err := auth.NewJWTManager("router-test-secret-32-bytes-key!!", 15*time.Minute, clk.Now)
	require.NoError(t, err)

	svc := service.NewAuthService(service.AuthServiceDeps{
		TxMgr:         stubTxMgr{},
		Users:         &stubUsers{rows: make(map[uuid.UUID]entity.User)},
		RefreshTokens: &stubRefresh{rows: make(map[uuid.UUID]entity.RefreshToken)},
		Hasher:        hasher,
		JWTIssuer:     jwtMgr,
		RefreshCodec:  auth.NewRefreshTokenManager(),
		Clock:         clk,
		RefreshTTL:    720 * time.Hour,
	})

	ipLim := middleware.NewKeyRateLimiter(ipLimit, time.Minute, clk.Now)
	emailLim := middleware.NewKeyRateLimiter(emailLimit, time.Minute, clk.Now)

	return router.New(router.Deps{
		CORSAllowedOrigins: []string{"http://localhost:3000"},
		HealthHandler:      handler.NewHealthHandler(fakePinger{}),
		AuthHandler:        handler.NewAuthHandler(svc),
		TokenVerifier:      jwtMgr,
		AuthRateLimiter:    middleware.AuthRateLimit(ipLim, emailLim),
	})
}

func TestAuthEndpoints_EndToEndHTTPFlow(t *testing.T) {
	t.Parallel()

	srv := newAuthTestServer(t, 50, 10)

	doJSON := func(method, path, body, bearer string) *httptest.ResponseRecorder {
		var rdr *strings.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		} else {
			rdr = strings.NewReader("")
		}
		req := httptest.NewRequestWithContext(t.Context(), method, path, rdr)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// 1. Validation error on short password
	badReg := doJSON(http.MethodPost, "/api/v1/auth/register", `{"email":"budi@example.com","password":"123","name":"Budi"}`, "")
	require.Equal(t, http.StatusBadRequest, badReg.Code)
	require.Contains(t, badReg.Body.String(), "VALIDATION_ERROR")

	// 2. Successful registration returns 201 + user + token pair (without password_hash)
	regRec := doJSON(http.MethodPost, "/api/v1/auth/register", `{"email":"budi@example.com","password":"password123","name":"Budi"}`, "")
	require.Equal(t, http.StatusCreated, regRec.Code)
	require.NotContains(t, regRec.Body.String(), "password")

	var regEnv struct {
		Data dto.AuthResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(regRec.Body.Bytes(), &regEnv))
	require.Equal(t, "budi@example.com", regEnv.Data.User.Email)
	require.NotEmpty(t, regEnv.Data.AccessToken)
	require.NotEmpty(t, regEnv.Data.RefreshToken)

	// 3. Duplicate registration returns 409 CONFLICT
	dupRec := doJSON(http.MethodPost, "/api/v1/auth/register", `{"email":"BUDI@example.com","password":"password123","name":"Budi"}`, "")
	require.Equal(t, http.StatusConflict, dupRec.Code)

	// 4. GET /api/v1/me requires valid Bearer token and returns authenticated user only
	unauthMe := doJSON(http.MethodGet, "/api/v1/me", "", "")
	require.Equal(t, http.StatusUnauthorized, unauthMe.Code)

	badBearerMe := doJSON(http.MethodGet, "/api/v1/me", "", "invalid.jwt.token")
	require.Equal(t, http.StatusUnauthorized, badBearerMe.Code)

	okMe := doJSON(http.MethodGet, "/api/v1/me", "", regEnv.Data.AccessToken)
	require.Equal(t, http.StatusOK, okMe.Code)
	require.Contains(t, okMe.Body.String(), "budi@example.com")

	// 5. Refresh rotates token; reusing old token revokes entire family
	refRec := doJSON(http.MethodPost, "/api/v1/auth/refresh", `{"refresh_token":"`+regEnv.Data.RefreshToken+`"}`, "")
	require.Equal(t, http.StatusOK, refRec.Code)

	var refEnv struct {
		Data dto.TokenPairResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(refRec.Body.Bytes(), &refEnv))

	reuseRec := doJSON(http.MethodPost, "/api/v1/auth/refresh", `{"refresh_token":"`+regEnv.Data.RefreshToken+`"}`, "")
	require.Equal(t, http.StatusUnauthorized, reuseRec.Code)

	revokedChildRec := doJSON(http.MethodPost, "/api/v1/auth/refresh", `{"refresh_token":"`+refEnv.Data.RefreshToken+`"}`, "")
	require.Equal(t, http.StatusUnauthorized, revokedChildRec.Code)

	// 6. PATCH /api/v1/me updates display name; POST /api/v1/me/password rotates credentials and revokes sessions
	patchMe := doJSON(http.MethodPatch, "/api/v1/me", `{"name":"Budi Santoso"}`, regEnv.Data.AccessToken)
	require.Equal(t, http.StatusOK, patchMe.Code)
	require.Contains(t, patchMe.Body.String(), `"name":"Budi Santoso"`)

	loginBeforePw := doJSON(http.MethodPost, "/api/v1/auth/login", `{"email":"budi@example.com","password":"password123"}`, "")
	require.Equal(t, http.StatusOK, loginBeforePw.Code)
	var pwEnv struct {
		Data dto.AuthResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(loginBeforePw.Body.Bytes(), &pwEnv))

	badPwRec := doJSON(http.MethodPost, "/api/v1/me/password", `{"current_password":"wrongpassword","new_password":"newpassword123"}`, pwEnv.Data.AccessToken)
	require.Equal(t, http.StatusUnauthorized, badPwRec.Code)

	okPwRec := doJSON(http.MethodPost, "/api/v1/me/password", `{"current_password":"password123","new_password":"newpassword123"}`, pwEnv.Data.AccessToken)
	require.Equal(t, http.StatusOK, okPwRec.Code)
	require.JSONEq(t, `{"data":{"status":"password_updated"}}`, okPwRec.Body.String())

	// Refresh token issued before password change is revoked.
	revokedAfterPw := doJSON(http.MethodPost, "/api/v1/auth/refresh", `{"refresh_token":"`+pwEnv.Data.RefreshToken+`"}`, "")
	require.Equal(t, http.StatusUnauthorized, revokedAfterPw.Code)

	// 7. Login with new password + Logout (empty body revokes all sessions of user)
	loginRec := doJSON(http.MethodPost, "/api/v1/auth/login", `{"email":"budi@example.com","password":"newpassword123"}`, "")
	require.Equal(t, http.StatusOK, loginRec.Code)
	var loginEnv struct {
		Data dto.AuthResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(loginRec.Body.Bytes(), &loginEnv))

	logoutReq := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/auth/logout", bytes.NewReader(nil))
	logoutReq.Header.Set("Authorization", "Bearer "+loginEnv.Data.AccessToken)
	logoutRec := httptest.NewRecorder()
	srv.ServeHTTP(logoutRec, logoutReq)
	require.Equal(t, http.StatusOK, logoutRec.Code)

	afterLogoutRef := doJSON(http.MethodPost, "/api/v1/auth/refresh", `{"refresh_token":"`+loginEnv.Data.RefreshToken+`"}`, "")
	require.Equal(t, http.StatusUnauthorized, afterLogoutRef.Code)
}

func TestAuthRateLimiting_PerEmailAndPerIP(t *testing.T) {
	t.Parallel()

	// Allow 10 per IP, but only 2 per email per minute.
	srv := newAuthTestServer(t, 10, 2)

	sendLogin := func(email string) *httptest.ResponseRecorder {
		body := `{"email":"` + email + `","password":"wrongpassword"}`
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "203.0.113.10:54321"
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	require.Equal(t, http.StatusUnauthorized, sendLogin("target@example.com").Code)
	require.Equal(t, http.StatusUnauthorized, sendLogin("TARGET@example.com").Code)

	// 3rd attempt on same normalized email hits 429 RATE_LIMITED
	third := sendLogin("target@example.com")
	require.Equal(t, http.StatusTooManyRequests, third.Code)
	require.NotEmpty(t, third.Header().Get("Retry-After"))
	require.Contains(t, third.Body.String(), "RATE_LIMITED")

	// Different email from same IP still allowed until IP limit is reached
	other := sendLogin("other@example.com")
	require.Equal(t, http.StatusUnauthorized, other.Code)
}
