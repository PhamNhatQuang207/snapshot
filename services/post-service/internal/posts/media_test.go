package posts

import (
	"errors"
	"testing"
)

func TestValidateUploadRequest(t *testing.T) {
	ext, err := ValidateUploadRequest("image/jpeg", 1024)
	if err != nil || ext != ".jpg" {
		t.Fatalf("jpeg got (%q, %v), want (.jpg, nil)", ext, err)
	}
	if ext, err := ValidateUploadRequest("image/png", MaxUploadBytes); err != nil || ext != ".png" {
		t.Fatalf("png at max got (%q, %v), want (.png, nil)", ext, err)
	}
	if ext, err := ValidateUploadRequest("image/webp", 1); err != nil || ext != ".webp" {
		t.Fatalf("webp min got (%q, %v), want (.webp, nil)", ext, err)
	}
	for _, tc := range []struct {
		name string
		ct   string
		sz   int64
	}{
		{"gif disallowed", "image/gif", 100},
		{"svg disallowed", "image/svg+xml", 100},
		{"zero size", "image/jpeg", 0},
		{"negative size", "image/jpeg", -5},
		{"too large", "image/jpeg", MaxUploadBytes + 1},
	} {
		if _, err := ValidateUploadRequest(tc.ct, tc.sz); err == nil {
			t.Errorf("%s: expected error, got nil", tc.name)
		}
	}
}

func TestValidateMediaKey(t *testing.T) {
	owner := "11111111-1111-4111-8111-111111111111"
	other := "22222222-2222-4222-8222-222222222222"
	photo := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"

	valid := "media/uploads/" + owner + "/" + photo + ".jpg"
	if err := ValidateMediaKey(owner, valid); err != nil {
		t.Fatalf("valid key rejected: %v", err)
	}
	for _, bad := range []string{
		"media/uploads/" + other + "/" + photo + ".jpg",
		"media/thumbs/" + owner + "/" + photo + ".jpg",
		"media/uploads/" + owner + "/../" + photo + ".jpg",
		"media/uploads/" + owner + "/not-a-uuid.jpg",
		"media/uploads/" + owner + "/" + photo + ".gif",
		"media/uploads/" + owner + "/AAAAAAAA-AAAA-4AAA-8AAA-AAAAAAAAAAAA.jpg",
	} {
		if err := ValidateMediaKey(owner, bad); !errors.Is(err, errInvalidMediaKey) {
			t.Errorf("key %q: got %v, want errInvalidMediaKey", bad, err)
		}
	}
	if err := ValidateMediaKey("", "media/uploads//"+photo+".jpg"); !errors.Is(err, errInvalidMediaKey) {
		t.Errorf("empty authorID: got %v, want errInvalidMediaKey", err)
	}
}

func TestMediaURLs(t *testing.T) {
	if img, thumb := MediaURLs(""); img != "" || thumb != "" {
		t.Fatalf("empty got (%q, %q), want empty", img, thumb)
	}
	img, thumb := MediaURLs("media/uploads/u1/p1.webp")
	if img != "/media/uploads/u1/p1.webp" || thumb != "/media/thumbs/u1/p1.jpg" {
		t.Fatalf("got (%q, %q)", img, thumb)
	}
}
