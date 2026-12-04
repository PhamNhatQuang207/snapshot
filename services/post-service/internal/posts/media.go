package posts

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
	"github.com/google/uuid"
)

// MaxUploadBytes caps photo uploads at 5 MiB.
const MaxUploadBytes int64 = 5 << 20

const presignTTL = 5 * time.Minute

var allowedImageTypes = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/webp": ".webp",
}

var (
	errInvalidContentType = errors.New("content_type must be image/jpeg, image/png, or image/webp")
	errInvalidSize        = errors.New("size_bytes must be between 1 and 5242880")
	errInvalidMediaKey    = errors.New("invalid media_key")
)

// MediaStore issues browser upload URLs and verifies objects exist in S3.
type MediaStore interface {
	PresignUpload(ctx context.Context, key, contentType string, sizeBytes int64) (string, error)
	Exists(ctx context.Context, key string) (bool, error)
}

// ValidateUploadRequest checks the requested MIME type and byte size, returning the file extension.
func ValidateUploadRequest(contentType string, sizeBytes int64) (string, error) {
	ext, ok := allowedImageTypes[strings.TrimSpace(contentType)]
	if !ok {
		return "", errInvalidContentType
	}
	if sizeBytes <= 0 || sizeBytes > MaxUploadBytes {
		return "", errInvalidSize
	}
	return ext, nil
}

// ValidateMediaKey ensures mediaKey belongs to authorID and follows media/uploads/<uuid>/<uuid>.<ext>.
func ValidateMediaKey(authorID, mediaKey string) error {
	const prefix = "media/uploads/"
	if authorID == "" || !strings.HasPrefix(mediaKey, prefix) {
		return errInvalidMediaKey
	}
	rest := strings.TrimPrefix(mediaKey, prefix)
	userID, filename, ok := strings.Cut(rest, "/")
	if !ok || userID != authorID || strings.Contains(filename, "/") {
		return errInvalidMediaKey
	}
	ext := path.Ext(filename)
	switch ext {
	case ".jpg", ".png", ".webp":
	default:
		return errInvalidMediaKey
	}
	stem := strings.TrimSuffix(filename, ext)
	if id, err := uuid.Parse(stem); err != nil || id.String() != stem {
		return errInvalidMediaKey
	}
	return nil
}

// MediaURLs converts an upload key into CloudFront paths for the original and thumbnail.
func MediaURLs(mediaKey string) (imageURL, thumbURL string) {
	const prefix = "media/uploads/"
	if !strings.HasPrefix(mediaKey, prefix) {
		return "", ""
	}
	rest := strings.TrimPrefix(mediaKey, prefix)
	ext := path.Ext(rest)
	if ext == "" || len(rest) <= len(ext) {
		return "", ""
	}
	stem := strings.TrimSuffix(rest, ext)
	return "/media/uploads/" + rest, "/media/thumbs/" + stem + ".jpg"
}

// S3MediaStore implements MediaStore backed by AWS S3 (or Moto locally).
type S3MediaStore struct {
	bucket        string
	client        *s3.Client
	presignClient *s3.PresignClient
}

// NewS3MediaStore constructs an S3MediaStore. publicEndpoint overrides the host used when
// presigning URLs so browsers outside Docker can reach Moto while HeadObject stays internal.
func NewS3MediaStore(bucket, publicEndpoint string, baseCfg aws.Config) *S3MediaStore {
	internal := s3.NewFromConfig(baseCfg, func(o *s3.Options) {
		if baseCfg.BaseEndpoint != nil && *baseCfg.BaseEndpoint != "" {
			o.UsePathStyle = true
		}
	})
	presignBase := s3.NewFromConfig(baseCfg, func(o *s3.Options) {
		// Browsers upload raw bytes without SDK checksum headers, so never sign x-amz-checksum-* into the URL.
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		if publicEndpoint != "" {
			o.BaseEndpoint = aws.String(publicEndpoint)
			o.UsePathStyle = true
		} else if baseCfg.BaseEndpoint != nil && *baseCfg.BaseEndpoint != "" {
			o.UsePathStyle = true
		}
	})
	return &S3MediaStore{
		bucket:        bucket,
		client:        internal,
		presignClient: s3.NewPresignClient(presignBase),
	}
}

// PresignUpload returns a short-lived PUT URL locked to contentType and sizeBytes.
func (s *S3MediaStore) PresignUpload(ctx context.Context, key, contentType string, sizeBytes int64) (string, error) {
	out, err := s.presignClient.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(s.bucket),
		Key:           aws.String(key),
		ContentType:   aws.String(contentType),
		ContentLength: aws.Int64(sizeBytes),
	}, s3.WithPresignExpires(presignTTL))
	if err != nil {
		return "", fmt.Errorf("presign upload: %w", err)
	}
	return out.URL, nil
}

// Exists checks whether key has been uploaded to the media bucket.
func (s *S3MediaStore) Exists(ctx context.Context, key string) (bool, error) {
	_, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err == nil {
		return true, nil
	}
	var respErr *smithyhttp.ResponseError
	if errors.As(err, &respErr) && respErr.HTTPStatusCode() == http.StatusNotFound {
		return false, nil
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) && (apiErr.ErrorCode() == "NotFound" || apiErr.ErrorCode() == "NoSuchKey") {
		return false, nil
	}
	return false, fmt.Errorf("head object: %w", err)
}
