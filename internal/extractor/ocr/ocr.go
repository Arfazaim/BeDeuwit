// Package ocr abstracts optical character recognition engines behind a swappable interface.
package ocr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

const tesseractTimeout = 10 * time.Second

// ErrNoOCRText indicates no text could be extracted from the supplied receipt image.
var ErrNoOCRText = errors.New("ocr produced empty text")

// ErrCloudNotImplemented indicates the cloud OCR provider has no driver yet.
var ErrCloudNotImplemented = errors.New("cloud ocr provider is not implemented")

// Engine extracts plain UTF-8 text from sanitized receipt image bytes.
type Engine interface {
	Recognize(ctx context.Context, imageBytes []byte, clientText string) (text string, engineName string, err error)
}

// ConfigurableEngine supports on-device client OCR hints and local Tesseract CLI execution.
type ConfigurableEngine struct {
	provider   string
	binaryPath string
}

// NewEngine constructs an OCR Engine for provider ("tesseract", "client", or "cloud").
func NewEngine(provider string) *ConfigurableEngine {
	return &ConfigurableEngine{
		provider:   strings.ToLower(strings.TrimSpace(provider)),
		binaryPath: "tesseract",
	}
}

// Recognize extracts text using client-supplied OCR text when available, or invokes Tesseract with a strict timeout.
func (e *ConfigurableEngine) Recognize(ctx context.Context, imageBytes []byte, clientText string) (string, string, error) {
	if trimmed := strings.TrimSpace(clientText); trimmed != "" {
		return trimmed, "client", nil
	}

	if e.provider == "client" {
		return "", "client", ErrNoOCRText
	}

	if e.provider == "cloud" {
		return "", "cloud", ErrCloudNotImplemented
	}

	binPath, lookErr := exec.LookPath(e.binaryPath)
	if lookErr != nil {
		return "", e.provider, fmt.Errorf("ocr binary %q unavailable: %w", e.binaryPath, lookErr)
	}

	tmpFile, err := os.CreateTemp("", "beduwit-ocr-*.img")
	if err != nil {
		return "", "tesseract", fmt.Errorf("create ocr temp file: %w", err)
	}
	tmpName := tmpFile.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if _, err := tmpFile.Write(imageBytes); err != nil {
		_ = tmpFile.Close()
		return "", "tesseract", fmt.Errorf("write ocr temp file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return "", "tesseract", fmt.Errorf("close ocr temp file: %w", err)
	}

	ocrCtx, cancel := context.WithTimeout(ctx, tesseractTimeout)
	defer cancel()

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ocrCtx, binPath, tmpName, "stdout", "-l", "ind+eng")
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		// Retry with English-only traineddata if Indonesian pack is not installed.
		stdout.Reset()
		stderr.Reset()
		fallbackCmd := exec.CommandContext(ocrCtx, binPath, tmpName, "stdout")
		fallbackCmd.Stdout = &stdout
		fallbackCmd.Stderr = &stderr
		if fbErr := fallbackCmd.Run(); fbErr != nil {
			return "", "tesseract", fmt.Errorf("run tesseract: %w", err)
		}
	}

	out := strings.TrimSpace(stdout.String())
	if out == "" {
		return "", "tesseract", ErrNoOCRText
	}
	return out, "tesseract", nil
}
