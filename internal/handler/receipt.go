package handler

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/dto"
	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/service"
)

const defaultMaxUploadBytes int64 = 10 << 20

// ReceiptUseCase defines receipt scan and read operations consumed by ReceiptHandler.
type ReceiptUseCase interface {
	Scan(ctx context.Context, userID uuid.UUID, in service.ScanReceiptInput) (entity.Receipt, error)
	GetByID(ctx context.Context, userID, receiptID uuid.UUID) (entity.Receipt, error)
	GetImage(ctx context.Context, userID, receiptID uuid.UUID) ([]byte, string, error)
}

// ReceiptHandler handles /api/v1/receipts endpoints.
type ReceiptHandler struct {
	receipts       ReceiptUseCase
	maxUploadBytes int64
}

// NewReceiptHandler constructs a ReceiptHandler enforcing maxUploadBytes per image upload.
func NewReceiptHandler(receipts ReceiptUseCase, maxUploadBytes int64) *ReceiptHandler {
	if maxUploadBytes <= 0 {
		maxUploadBytes = defaultMaxUploadBytes
	}
	return &ReceiptHandler{
		receipts:       receipts,
		maxUploadBytes: maxUploadBytes,
	}
}

// Scan handles POST /api/v1/receipts/scan (multipart/form-data field "image").
func (h *ReceiptHandler) Scan(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	// Allow 64 KiB of multipart envelope headers around the image payload.
	wireLimit := h.maxUploadBytes + (64 << 10)
	if c.Request.ContentLength > wireLimit {
		RespondError(c, apperror.PayloadTooLarge("Uploaded receipt exceeds maximum allowed file size"))
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, wireLimit)

	fileHeader, err := c.FormFile("image")
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			RespondError(c, apperror.PayloadTooLarge("Uploaded receipt exceeds maximum allowed file size"))
			return
		}
		RespondError(c, apperror.Validation(
			"Multipart image upload is required",
			apperror.FieldIssue{Field: "image", Issue: "multipart file field 'image' is required"},
		))
		return
	}

	if fileHeader.Size > h.maxUploadBytes {
		RespondError(c, apperror.PayloadTooLarge("Uploaded receipt exceeds maximum allowed file size"))
		return
	}

	f, err := fileHeader.Open()
	if err != nil {
		RespondError(c, apperror.Validation("Failed to open uploaded image"))
		return
	}
	defer func() { _ = f.Close() }()

	imgBytes, err := io.ReadAll(io.LimitReader(f, h.maxUploadBytes+1))
	if err != nil {
		RespondError(c, err)
		return
	}
	if int64(len(imgBytes)) > h.maxUploadBytes {
		RespondError(c, apperror.PayloadTooLarge("Uploaded receipt exceeds maximum allowed file size"))
		return
	}

	rec, err := h.receipts.Scan(c.Request.Context(), userID, service.ScanReceiptInput{
		ImageBytes:    imgBytes,
		ClientOCRText: c.PostForm("ocr_text"),
	})
	if err != nil {
		RespondError(c, err)
		return
	}

	OK(c, dto.NewReceiptResponse(rec))
}

// GetByID handles GET /api/v1/receipts/:id.
func (h *ReceiptHandler) GetByID(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	receiptID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	rec, err := h.receipts.GetByID(c.Request.Context(), userID, receiptID)
	if err != nil {
		RespondError(c, err)
		return
	}

	OK(c, dto.NewReceiptResponse(rec))
}

// GetImage handles GET /api/v1/receipts/:id/image.
func (h *ReceiptHandler) GetImage(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	receiptID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	data, mimeType, err := h.receipts.GetImage(c.Request.Context(), userID, receiptID)
	if err != nil {
		RespondError(c, err)
		return
	}

	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "private, max-age=300")
	c.Data(http.StatusOK, mimeType, data)
}
