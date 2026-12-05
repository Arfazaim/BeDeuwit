package storage

import (
	"errors"

	"github.com/ilota/beduwit-api/internal/apperror"
)

// ImageSanitizer adapts SanitizeReceiptImage to the consumer interface declared in internal/service.
type ImageSanitizer struct{}

// NewImageSanitizer constructs an ImageSanitizer.
func NewImageSanitizer() ImageSanitizer {
	return ImageSanitizer{}
}

// Sanitize sniffs MIME content, checks dimensions, strips EXIF/GPS metadata, and maps errors to apperror.
func (ImageSanitizer) Sanitize(raw []byte) ([]byte, string, string, string, error) {
	res, err := SanitizeReceiptImage(raw)
	if err != nil {
		switch {
		case errors.Is(err, ErrEmptyImage):
			return nil, "", "", "", apperror.Validation("Image file is required", apperror.FieldIssue{Field: "image", Issue: "must not be empty"})
		case errors.Is(err, ErrUnsupportedMIME):
			return nil, "", "", "", apperror.Validation("Unsupported image format", apperror.FieldIssue{Field: "image", Issue: "must be image/jpeg, image/png, or image/webp"})
		case errors.Is(err, ErrInvalidDimensions):
			return nil, "", "", "", apperror.Validation("Image dimensions exceed limit", apperror.FieldIssue{Field: "image", Issue: "dimensions must not exceed 8000x8000 or 25 megapixels"})
		case errors.Is(err, ErrCorruptImage):
			return nil, "", "", "", apperror.ReceiptUnprocessable("Uploaded image could not be decoded")
		default:
			return nil, "", "", "", apperror.Internal(err)
		}
	}
	return res.Bytes, res.MIMEType, res.Extension, res.OriginalSHA256, nil
}
