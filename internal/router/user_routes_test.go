package router_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/auth"
	"github.com/ilota/beduwit-api/internal/handler"
	"github.com/ilota/beduwit-api/internal/router"
)

type stubUserEraser struct {
	existing map[uuid.UUID]bool
}

func (s *stubUserEraser) DeleteAccount(_ context.Context, userID uuid.UUID) error {
	if !s.existing[userID] {
		return apperror.NotFound("User not found")
	}
	delete(s.existing, userID)
	return nil
}

func TestDeleteMeEndpoint(t *testing.T) {
	t.Parallel()

	clk := &stubClock{now: time.Date(2026, 12, 22, 4, 0, 0, 0, time.UTC)}
	jwtMgr, err := auth.NewJWTManager("router-delete-me-secret-32-bytes!", 15*time.Minute, clk.Now)
	require.NoError(t, err)

	userA, _ := uuid.NewV7()
	tokA, _, err := jwtMgr.IssueAccessToken(userA)
	require.NoError(t, err)

	eraser := &stubUserEraser{existing: map[uuid.UUID]bool{userA: true}}
	srv := router.New(router.Deps{
		CORSAllowedOrigins: []string{"http://localhost:3000"},
		UserHandler:        handler.NewUserHandler(eraser),
		TokenVerifier:      jwtMgr,
	})

	doDelete := func(tok string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/api/v1/me", nil)
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	require.Equal(t, http.StatusUnauthorized, doDelete("").Code)

	okRec := doDelete(tokA)
	require.Equal(t, http.StatusOK, okRec.Code)
	require.JSONEq(t, `{"data":{"status":"deleted"}}`, okRec.Body.String())

	// Second delete after erasure returns 404 NOT_FOUND.
	require.Equal(t, http.StatusNotFound, doDelete(tokA).Code)
}
