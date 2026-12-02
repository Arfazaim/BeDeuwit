package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"

	"github.com/ilota/beduwit-api/internal/apperror"
)

func bindJSON(c *gin.Context, dst any) bool {
	err := c.ShouldBindJSON(dst)
	if err == nil {
		return true
	}

	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		RespondError(c, err)
		return false
	}

	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) && typeErr.Field != "" {
		RespondError(c, apperror.Validation(
			"Request validation failed",
			apperror.FieldIssue{
				Field: typeErr.Field,
				Issue: fmt.Sprintf("must be of type %s", typeErr.Type.String()),
			},
		))
		return false
	}

	var valErrs validator.ValidationErrors
	if errors.As(err, &valErrs) {
		issues := make([]apperror.FieldIssue, 0, len(valErrs))
		for _, fe := range valErrs {
			issues = append(issues, apperror.FieldIssue{
				Field: toSnakeCase(fe.Field()),
				Issue: describeValidationError(fe),
			})
		}
		RespondError(c, apperror.Validation("Request validation failed", issues...))
		return false
	}

	RespondError(c, apperror.Validation("Malformed JSON request body"))
	return false
}

func parseUUIDParam(c *gin.Context, param string) (uuid.UUID, bool) {
	raw := strings.TrimSpace(c.Param(param))
	id, err := uuid.Parse(raw)
	if err != nil || id == uuid.Nil {
		RespondError(c, apperror.Validation(
			"Invalid path parameter",
			apperror.FieldIssue{Field: param, Issue: "must be a valid UUID"},
		))
		return uuid.Nil, false
	}
	return id, true
}

func describeValidationError(fe validator.FieldError) string {
	switch fe.Tag() {
	case "required":
		return "is required"
	case "email":
		return "must be a valid email address"
	case "min":
		return fmt.Sprintf("must be at least %s characters", fe.Param())
	case "max":
		return fmt.Sprintf("must not exceed %s characters", fe.Param())
	case "len":
		return fmt.Sprintf("must be exactly %s characters", fe.Param())
	case "oneof":
		return fmt.Sprintf("must be one of: %s", strings.ReplaceAll(fe.Param(), " ", ", "))
	default:
		return fmt.Sprintf("failed %s validation", fe.Tag())
	}
}

func toSnakeCase(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 4)
	for i, r := range s {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(r))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
