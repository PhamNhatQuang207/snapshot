package thumb

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"strings"
	"testing"
)

func encodeTestJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 255, G: 90, B: 54, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.NRGBA{R: 56, G: 189, B: 248, A: 128})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestThumbKeyFor(t *testing.T) {
	if got, ok := ThumbKeyFor("media/uploads/u1/p1.png"); !ok || got != "media/thumbs/u1/p1.jpg" {
		t.Fatalf("got (%q, %v), want (media/thumbs/u1/p1.jpg, true)", got, ok)
	}
	for _, skip := range []string{
		"media/thumbs/u1/p1.jpg",
		"other/u1/p1.jpg",
		"media/uploads/noext",
	} {
		if got, ok := ThumbKeyFor(skip); ok {
			t.Errorf("key %q: got (%q, true), want false", skip, got)
		}
	}
}

func TestResize(t *testing.T) {
	// Landscape 1200x800 -> 600x400.
	out, err := Resize(bytes.NewReader(encodeTestJPEG(t, 1200, 800)))
	if err != nil {
		t.Fatalf("resize landscape: %v", err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil || cfg.Width != 600 || cfg.Height != 400 {
		t.Fatalf("landscape output = %+v (err=%v), want 600x400", cfg, err)
	}

	// Portrait transparent PNG 800x1600 -> 300x600 JPEG.
	out, err = Resize(bytes.NewReader(encodeTestPNG(t, 800, 1600)))
	if err != nil {
		t.Fatalf("resize portrait: %v", err)
	}
	cfg, fmtName, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil || fmtName != "jpeg" || cfg.Width != 300 || cfg.Height != 600 {
		t.Fatalf("portrait output = %dx%d %s (err=%v), want 300x600 jpeg", cfg.Width, cfg.Height, fmtName, err)
	}

	// Small image 400x300 is not upscaled.
	out, err = Resize(bytes.NewReader(encodeTestJPEG(t, 400, 300)))
	if err != nil {
		t.Fatalf("resize small: %v", err)
	}
	cfg, _, err = image.DecodeConfig(bytes.NewReader(out))
	if err != nil || cfg.Width != 400 || cfg.Height != 300 {
		t.Fatalf("small output = %dx%d (err=%v), want 400x300", cfg.Width, cfg.Height, err)
	}

	// Corrupt bytes fail.
	if _, err := Resize(strings.NewReader("not-an-image")); err == nil {
		t.Fatal("expected error for corrupt bytes")
	}

	// Dimension bomb guard (>8000 px) rejects before full pixel decode.
	tiny := encodeTestPNG(t, 1, 1)
	withPNGSize := func(w, h uint32) []byte {
		b := append([]byte(nil), tiny...)
		// PNG IHDR chunk: type "IHDR" [12:16], width [16:20], height [20:24], remaining data [24:29], CRC [29:33].
		binary.BigEndian.PutUint32(b[16:20], w)
		binary.BigEndian.PutUint32(b[20:24], h)
		binary.BigEndian.PutUint32(b[29:33], crc32.ChecksumIEEE(b[12:29]))
		return b
	}
	if _, err := Resize(bytes.NewReader(withPNGSize(9000, 1))); !errors.Is(err, errInvalidDimension) {
		t.Fatalf("9000x1 err = %v, want errInvalidDimension", err)
	}

	// Pixel-count bomb guard (8000x8000 = 64MP > 25MP) rejects before full pixel decode.
	if _, err := Resize(bytes.NewReader(withPNGSize(8000, 8000))); !errors.Is(err, errInvalidDimension) {
		t.Fatalf("8000x8000 err = %v, want errInvalidDimension", err)
	}
}

type fakeObjectStore struct {
	objects     map[string][]byte
	putCT       string
	putCache    string
	putKey      string
	getCalled   bool
	putCalled   bool
}

func (f *fakeObjectStore) Get(_ context.Context, _, key string) (io.ReadCloser, error) {
	f.getCalled = true
	b, ok := f.objects[key]
	if !ok {
		return nil, io.EOF
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func (f *fakeObjectStore) Put(_ context.Context, _, key, contentType, cacheControl string, body []byte) error {
	f.putCalled = true
	f.putKey = key
	f.putCT = contentType
	f.putCache = cacheControl
	f.objects[key] = append([]byte(nil), body...)
	return nil
}

func TestProcessor_Process(t *testing.T) {
	store := &fakeObjectStore{
		objects: map[string][]byte{
			"media/uploads/u1/p1.png": encodeTestPNG(t, 1000, 500),
		},
	}
	proc := NewProcessor(store)

	if err := proc.Process(context.Background(), "b", "media/uploads/u1/p1.png"); err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if store.putKey != "media/thumbs/u1/p1.jpg" || store.putCT != "image/jpeg" || store.putCache != ThumbCacheControl {
		t.Fatalf("put metadata = (%q, %q, %q)", store.putKey, store.putCT, store.putCache)
	}

	// Loop guard: non-upload key is ignored without Get or Put.
	store.getCalled, store.putCalled = false, false
	if err := proc.Process(context.Background(), "b", "media/thumbs/u1/p1.jpg"); err != nil {
		t.Fatalf("non-upload key error: %v", err)
	}
	if store.getCalled || store.putCalled {
		t.Fatal("expected non-upload key to skip Get and Put")
	}

	// Oversized object (>5 MiB) returns error without uploading.
	store.objects["media/uploads/u1/big.jpg"] = make([]byte, MaxInputBytes+1)
	store.putCalled = false
	if err := proc.Process(context.Background(), "b", "media/uploads/u1/big.jpg"); err == nil {
		t.Fatal("expected oversized object error")
	}
	if store.putCalled {
		t.Fatal("expected oversized object not to upload")
	}
}
