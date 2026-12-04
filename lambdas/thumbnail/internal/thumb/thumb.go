// Package thumb resizes uploaded images into JPEG thumbnails stored under media/thumbs/.
package thumb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png"
	"io"
	"path"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	MaxInputBytes     = 5 << 20
	MaxDimension      = 8000
	MaxPixels   int64 = 25_000_000
	MaxThumbEdge      = 600
	JPEGQuality       = 85
	ThumbCacheControl = "public, max-age=31536000, immutable"
)

var (
	errImageTooLarge    = errors.New("image exceeds maximum size")
	errInvalidDimension = errors.New("image dimensions out of bounds")
)

// ThumbKeyFor maps media/uploads/<rest>.<ext> to media/thumbs/<rest>.jpg.
// Any other prefix returns ("", false) as a loop guard.
func ThumbKeyFor(uploadKey string) (string, bool) {
	const prefix = "media/uploads/"
	if !strings.HasPrefix(uploadKey, prefix) {
		return "", false
	}
	rest := strings.TrimPrefix(uploadKey, prefix)
	ext := path.Ext(rest)
	if ext == "" || len(rest) <= len(ext) {
		return "", false
	}
	stem := strings.TrimSuffix(rest, ext)
	return "media/thumbs/" + stem + ".jpg", true
}

// Resize validates, decodes, scales down (never up) to at most 600 px on the longest edge,
// composites any transparency over white, and encodes a JPEG thumbnail.
func Resize(r io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, MaxInputBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read image: %w", err)
	}
	if len(raw) > MaxInputBytes {
		return nil, errImageTooLarge
	}

	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("decode image header: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > MaxDimension || cfg.Height > MaxDimension {
		return nil, errInvalidDimension
	}
	if int64(cfg.Width)*int64(cfg.Height) > MaxPixels {
		return nil, errInvalidDimension
	}

	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("decode image: %w", err)
	}

	dstW, dstH := fitBounds(src.Bounds().Dx(), src.Bounds().Dy(), MaxThumbEdge)
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	if dstW == src.Bounds().Dx() && dstH == src.Bounds().Dy() {
		draw.Draw(dst, dst.Bounds(), src, src.Bounds().Min, draw.Over)
	} else {
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	}

	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: JPEGQuality}); err != nil {
		return nil, fmt.Errorf("encode thumbnail jpeg: %w", err)
	}
	return out.Bytes(), nil
}

func fitBounds(w, h, maxEdge int) (int, int) {
	if w <= maxEdge && h <= maxEdge {
		return w, h
	}
	if w >= h {
		return maxEdge, max(1, h*maxEdge/w)
	}
	return max(1, w*maxEdge/h), maxEdge
}

// ObjectStore abstracts S3 get/put for unit testing.
type ObjectStore interface {
	Get(ctx context.Context, bucket, key string) (io.ReadCloser, error)
	Put(ctx context.Context, bucket, key, contentType, cacheControl string, body []byte) error
}

// S3ObjectStore reads uploads and writes thumbnails to AWS S3 (or Moto).
type S3ObjectStore struct {
	client *s3.Client
}

// NewS3ObjectStore constructs an S3ObjectStore using client.
func NewS3ObjectStore(client *s3.Client) *S3ObjectStore {
	return &S3ObjectStore{client: client}
}

func (s *S3ObjectStore) Get(ctx context.Context, bucket, key string) (io.ReadCloser, error) {
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return nil, err
	}
	return out.Body, nil
}

func (s *S3ObjectStore) Put(ctx context.Context, bucket, key, contentType, cacheControl string, body []byte) error {
	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:       aws.String(bucket),
		Key:          aws.String(key),
		Body:         bytes.NewReader(body),
		ContentType:  aws.String(contentType),
		CacheControl: aws.String(cacheControl),
	})
	return err
}

// Processor generates thumbnails for uploaded images.
type Processor struct {
	store ObjectStore
}

// NewProcessor constructs a Processor backed by store.
func NewProcessor(store ObjectStore) *Processor {
	return &Processor{store: store}
}

// Process downloads key if it is under media/uploads/, resizes it, and uploads the thumbnail.
func (p *Processor) Process(ctx context.Context, bucket, key string) error {
	thumbKey, ok := ThumbKeyFor(key)
	if !ok {
		return nil
	}
	body, err := p.store.Get(ctx, bucket, key)
	if err != nil {
		return fmt.Errorf("get %s/%s: %w", bucket, key, err)
	}
	defer body.Close()

	thumbBytes, err := Resize(body)
	if err != nil {
		return fmt.Errorf("resize %s/%s: %w", bucket, key, err)
	}
	if err := p.store.Put(ctx, bucket, thumbKey, "image/jpeg", ThumbCacheControl, thumbBytes); err != nil {
		return fmt.Errorf("put %s/%s: %w", bucket, thumbKey, err)
	}
	return nil
}
