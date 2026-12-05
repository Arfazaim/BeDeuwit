package storage

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"

	// Register WebP decoder alongside stdlib JPEG and PNG decoders.
	_ "golang.org/x/image/webp"
)

const (
	maxImageDimension = 8000
	maxImagePixels    = 25_000_000 // 25 MP anti-decompression-bomb cap
	jpegEncodeQuality = 85
)

// SanitizedImage holds re-encoded, EXIF-stripped image bytes and metadata.
type SanitizedImage struct {
	Bytes          []byte
	MIMEType       string
	Extension      string
	OriginalSHA256 string
	Width          int
	Height         int
}

// SanitizeReceiptImage sniffs content MIME type, checks pixel dimensions before full decode,
// and re-encodes from decoded pixels to strip EXIF/GPS metadata per AGENTS.md §9.2.
func SanitizeReceiptImage(raw []byte) (SanitizedImage, error) {
	if len(raw) == 0 {
		return SanitizedImage{}, ErrEmptyImage
	}

	sniffLen := min(512, len(raw))
	detectedMIME := http.DetectContentType(raw[:sniffLen])
	switch detectedMIME {
	case "image/jpeg", "image/png", "image/webp":
	default:
		return SanitizedImage{}, fmt.Errorf("%w: %s", ErrUnsupportedMIME, detectedMIME)
	}

	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return SanitizedImage{}, fmt.Errorf("%w: %w", ErrCorruptImage, err)
	}
	if cfg.Width < 1 || cfg.Height < 1 ||
		cfg.Width > maxImageDimension || cfg.Height > maxImageDimension ||
		int64(cfg.Width)*int64(cfg.Height) > maxImagePixels {
		return SanitizedImage{}, fmt.Errorf("%w: %dx%d", ErrInvalidDimensions, cfg.Width, cfg.Height)
	}

	sum := sha256.Sum256(raw)
	shaHex := hex.EncodeToString(sum[:])

	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return SanitizedImage{}, fmt.Errorf("%w: %w", ErrCorruptImage, err)
	}

	var out bytes.Buffer
	outMIME := "image/png"
	ext := "png"

	if detectedMIME == "image/jpeg" {
		if err := jpeg.Encode(&out, decoded, &jpeg.Options{Quality: jpegEncodeQuality}); err != nil {
			return SanitizedImage{}, fmt.Errorf("re-encode jpeg: %w", err)
		}
		outMIME = "image/jpeg"
		ext = "jpg"
	} else {
		if err := png.Encode(&out, decoded); err != nil {
			return SanitizedImage{}, fmt.Errorf("re-encode png: %w", err)
		}
	}

	return SanitizedImage{
		Bytes:          out.Bytes(),
		MIMEType:       outMIME,
		Extension:      ext,
		OriginalSHA256: shaHex,
		Width:          cfg.Width,
		Height:         cfg.Height,
	}, nil
}
