package entity

import "errors"

// Sentinel persistence errors translated into typed apperror values at the service boundary.
var (
	ErrNotFound = errors.New("entity not found")
	ErrConflict = errors.New("entity conflict")
	ErrInUse    = errors.New("entity is referenced and cannot be deleted")
)
