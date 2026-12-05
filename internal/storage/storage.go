// Package storage provides receipt image sanitization and pluggable object storage drivers.
package storage

import (
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// Sentinel errors returned during image sanitization and storage key validation.
var (
	ErrEmptyImage        = errors.New("image payload is empty")
	ErrUnsupportedMIME   = errors.New("unsupported image MIME type")
	ErrInvalidDimensions = errors.New("image dimensions exceed allowed bounds")
	ErrCorruptImage      = errors.New("corrupt or unreadable image data")
	ErrInvalidKey        = errors.New("invalid storage object key")
)

// BuildReceiptKey generates a server-controlled object key (never derived from client filenames).
func BuildReceiptKey(userID, receiptID uuid.UUID, ext string) (string, error) {
	if userID == uuid.Nil || receiptID == uuid.Nil {
		return "", ErrInvalidKey
	}
	cleanExt := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
	if cleanExt != "jpg" && cleanExt != "png" {
		return "", ErrInvalidKey
	}
	return fmt.Sprintf("receipts/%s/%s.%s", userID.String(), receiptID.String(), cleanExt), nil
}

func validateObjectKey(key string) error {
	if key == "" || strings.HasPrefix(key, "/") || strings.Contains(key, "..") ||
		strings.Contains(key, `\`) || strings.ContainsRune(key, 0) {
		return ErrInvalidKey
	}
	return nil
}
