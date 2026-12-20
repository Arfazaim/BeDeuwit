package storage_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/storage"
)

func makeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 20, G: 120, B: 220, A: 255})
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func makeJPEGWithFakeEXIFMarker(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	var rawJPEG bytes.Buffer
	require.NoError(t, jpeg.Encode(&rawJPEG, img, nil))

	src := rawJPEG.Bytes()
	// Inject a synthetic JPEG APP1 EXIF segment containing "GPSLatitude" right after SOI (FF D8).
	exifPayload := []byte("Exif\x00\x00GPSLatitude-SecretLocation")
	segLen := len(exifPayload) + 2
	app1 := []byte{0xFF, 0xE1, byte(segLen >> 8), byte(segLen & 0xFF)}
	app1 = append(app1, exifPayload...)

	var out bytes.Buffer
	out.Write(src[:2])
	out.Write(app1)
	out.Write(src[2:])
	return out.Bytes()
}

func TestSanitizeReceiptImage_SniffingAndEXIFStripping(t *testing.T) {
	t.Parallel()

	t.Run("strips EXIF/GPS APP1 segments from JPEG while keeping image valid", func(t *testing.T) {
		rawWithGPS := makeJPEGWithFakeEXIFMarker(t)
		require.Contains(t, string(rawWithGPS), "GPSLatitude-SecretLocation")

		sanitized, err := storage.SanitizeReceiptImage(rawWithGPS)
		require.NoError(t, err)
		require.Equal(t, "image/jpeg", sanitized.MIMEType)
		require.Equal(t, "jpg", sanitized.Extension)
		require.Len(t, sanitized.OriginalSHA256, 64)
		require.NotContains(t, string(sanitized.Bytes), "GPSLatitude-SecretLocation")
	})

	t.Run("accepts PNG and rejects spoofed non-image bytes", func(t *testing.T) {
		pngBytes := makeTestPNG(t, 64, 64)
		sanitized, err := storage.SanitizeReceiptImage(pngBytes)
		require.NoError(t, err)
		require.Equal(t, "image/png", sanitized.MIMEType)
		require.Equal(t, "png", sanitized.Extension)

		_, err = storage.SanitizeReceiptImage([]byte("<html><script>alert(1)</script></html>"))
		require.ErrorIs(t, err, storage.ErrUnsupportedMIME)

		_, err = storage.SanitizeReceiptImage(nil)
		require.ErrorIs(t, err, storage.ErrEmptyImage)
	})
}

func TestLocalStorage_PutGetDeleteAndPathTraversalDefense(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	store, err := storage.NewLocalStorage(t.TempDir())
	require.NoError(t, err)

	uid, _ := uuid.NewV7()
	rid, _ := uuid.NewV7()
	key, err := storage.BuildReceiptKey(uid, rid, "png")
	require.NoError(t, err)

	payload := []byte("png-data")
	require.NoError(t, store.Put(ctx, key, "image/png", payload))

	got, err := store.Get(ctx, key)
	require.NoError(t, err)
	require.Equal(t, payload, got)

	require.NoError(t, store.Delete(ctx, key))
	_, err = store.Get(ctx, key)
	require.ErrorIs(t, err, entity.ErrNotFound)

	// Reject path traversal attempts
	require.ErrorIs(t, store.Put(ctx, "../escape.png", "image/png", payload), storage.ErrInvalidKey)
	require.ErrorIs(t, store.Put(ctx, "/etc/passwd", "image/png", payload), storage.ErrInvalidKey)
}

func TestLocalStorage_Ping(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	store, err := storage.NewLocalStorage(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, store.Ping(ctx))

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	require.ErrorIs(t, store.Ping(canceled), context.Canceled)
}
