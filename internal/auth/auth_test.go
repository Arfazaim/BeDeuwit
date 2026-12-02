package auth_test

import (
	"encoding/base64"
	"fmt"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/ilota/beduwit-api/internal/auth"
)

func TestPasswordHasher(t *testing.T) {
	t.Parallel()

	hasher, err := auth.NewPasswordHasher()
	require.NoError(t, err)

	hash1, err := hasher.Hash("correct-horse-battery")
	require.NoError(t, err)
	hash2, err := hasher.Hash("correct-horse-battery")
	require.NoError(t, err)
	require.NotEqual(t, hash1, hash2, "unique random salt per hash required")

	ok, err := hasher.Verify("correct-horse-battery", hash1)
	require.NoError(t, err)
	require.True(t, ok)

	ok, err = hasher.Verify("wrong-password", hash1)
	require.NoError(t, err)
	require.False(t, ok)

	_, err = hasher.Verify("anything", "not-a-valid-phc-string")
	require.Error(t, err)

	hasher.DummyVerify("probe-password")
}

func TestJWTManager(t *testing.T) {
	t.Parallel()

	fixedNow := time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC)
	now := fixedNow
	mgr, err := auth.NewJWTManager("test-secret-32-bytes-minimum-key!", 15*time.Minute, func() time.Time { return now })
	require.NoError(t, err)

	userID, err := uuid.NewV7()
	require.NoError(t, err)

	tok, expiresIn, err := mgr.IssueAccessToken(userID)
	require.NoError(t, err)
	require.Equal(t, int64(900), expiresIn)

	gotID, err := mgr.VerifyAccessToken(tok)
	require.NoError(t, err)
	require.Equal(t, userID, gotID)

	t.Run("rejects expired token", func(t *testing.T) {
		expiredMgr, err := auth.NewJWTManager("test-secret-32-bytes-minimum-key!", 15*time.Minute, func() time.Time {
			return fixedNow.Add(16 * time.Minute)
		})
		require.NoError(t, err)

		_, err = expiredMgr.VerifyAccessToken(tok)
		require.Error(t, err)
	})

	t.Run("rejects wrong signing secret", func(t *testing.T) {
		otherMgr, err := auth.NewJWTManager("different-secret-32-bytes-key!!!", 15*time.Minute, func() time.Time { return fixedNow })
		require.NoError(t, err)

		_, err = otherMgr.VerifyAccessToken(tok)
		require.Error(t, err)
	})

	t.Run("rejects alg=none unsigned token", func(t *testing.T) {
		hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
		payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(
			`{"sub":%q,"iat":%d,"exp":%d,"jti":"id-1"}`,
			userID.String(), fixedNow.Unix(), fixedNow.Add(10*time.Minute).Unix(),
		)))
		unsigned := hdr + "." + payload + "."

		_, err := mgr.VerifyAccessToken(unsigned)
		require.Error(t, err)
	})

	t.Run("rejects unexpected HS512 algorithm", func(t *testing.T) {
		hs512Tok := jwt.NewWithClaims(jwt.SigningMethodHS512, jwt.RegisteredClaims{
			Subject:   userID.String(),
			IssuedAt:  jwt.NewNumericDate(fixedNow),
			ExpiresAt: jwt.NewNumericDate(fixedNow.Add(10 * time.Minute)),
			ID:        "jti-hs512",
		})
		signed512, err := hs512Tok.SignedString([]byte("test-secret-32-bytes-minimum-key!"))
		require.NoError(t, err)

		_, err = mgr.VerifyAccessToken(signed512)
		require.Error(t, err)
	})
}

func TestRefreshTokenGeneration(t *testing.T) {
	t.Parallel()

	raw1, hash1, err := auth.GenerateRefreshToken()
	require.NoError(t, err)
	raw2, hash2, err := auth.GenerateRefreshToken()
	require.NoError(t, err)

	require.GreaterOrEqual(t, len(raw1), 43)
	require.Len(t, hash1, 64)
	require.NotEqual(t, raw1, raw2)
	require.NotEqual(t, hash1, hash2)
	require.Equal(t, hash1, auth.HashRefreshToken(raw1))
}
