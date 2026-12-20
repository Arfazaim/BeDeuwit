package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/ilota/beduwit-api/internal/entity"
)

const defaultS3CallTimeout = 15 * time.Second

// S3Config holds connection settings for S3-compatible / MinIO object storage.
type S3Config struct {
	Endpoint  string
	Bucket    string
	AccessKey string
	SecretKey string
}

// S3Storage persists objects in an S3-compatible bucket (AWS S3 or MinIO).
type S3Storage struct {
	client *minio.Client
	bucket string
}

// NewS3Storage constructs an S3Storage client from cfg.
func NewS3Storage(cfg S3Config) (*S3Storage, error) {
	bucket := strings.TrimSpace(cfg.Bucket)
	if bucket == "" {
		return nil, errors.New("s3 bucket is required")
	}

	host, secure, err := parseS3Endpoint(cfg.Endpoint)
	if err != nil {
		return nil, err
	}

	client, err := minio.New(host, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure: secure,
	})
	if err != nil {
		return nil, fmt.Errorf("create s3 client: %w", err)
	}

	return &S3Storage{
		client: client,
		bucket: bucket,
	}, nil
}

// Ping verifies the configured S3 bucket is reachable.
func (s *S3Storage) Ping(ctx context.Context) error {
	callCtx, cancel := context.WithTimeout(ctx, defaultS3CallTimeout)
	defer cancel()

	exists, err := s.client.BucketExists(callCtx, s.bucket)
	if err != nil {
		return fmt.Errorf("check s3 bucket: %w", err)
	}
	if !exists {
		return fmt.Errorf("s3 bucket %q does not exist", s.bucket)
	}
	return nil
}

// Put uploads data under key with a bounded context timeout.
func (s *S3Storage) Put(ctx context.Context, key, contentType string, data []byte) error {
	if err := validateObjectKey(key); err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, defaultS3CallTimeout)
	defer cancel()

	_, err := s.client.PutObject(callCtx, s.bucket, key, bytes.NewReader(data), int64(len(data)), minio.PutObjectOptions{
		ContentType: contentType,
	})
	if err != nil {
		return fmt.Errorf("s3 put object: %w", err)
	}
	return nil
}

// Get downloads the object bytes stored at key.
func (s *S3Storage) Get(ctx context.Context, key string) ([]byte, error) {
	if err := validateObjectKey(key); err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, defaultS3CallTimeout)
	defer cancel()

	obj, err := s.client.GetObject(callCtx, s.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("s3 get object: %w", err)
	}
	defer func() { _ = obj.Close() }()

	data, err := io.ReadAll(obj)
	if err != nil {
		var respErr minio.ErrorResponse
		if errors.As(err, &respErr) && respErr.Code == "NoSuchKey" {
			return nil, entity.ErrNotFound
		}
		return nil, fmt.Errorf("s3 read object: %w", err)
	}
	return data, nil
}

// Delete removes the object stored at key.
func (s *S3Storage) Delete(ctx context.Context, key string) error {
	if err := validateObjectKey(key); err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, defaultS3CallTimeout)
	defer cancel()

	if err := s.client.RemoveObject(callCtx, s.bucket, key, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("s3 delete object: %w", err)
	}
	return nil
}

func parseS3Endpoint(raw string) (host string, secure bool, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "s3.amazonaws.com", true, nil
	}
	if strings.Contains(trimmed, "://") {
		u, parseErr := url.Parse(trimmed)
		if parseErr != nil || u.Host == "" {
			return "", false, fmt.Errorf("invalid s3 endpoint %q", raw)
		}
		switch u.Scheme {
		case "https":
			return u.Host, true, nil
		case "http":
			return u.Host, false, nil
		default:
			return "", false, fmt.Errorf("unsupported s3 endpoint scheme %q", u.Scheme)
		}
	}
	return trimmed, true, nil
}
