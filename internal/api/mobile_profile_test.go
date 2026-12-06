package api

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"testing"
)

func TestValidateProfilePhotoAcceptsJPEGAndPNG(t *testing.T) {
	tests := []struct {
		name        string
		encode      func(*bytes.Buffer) error
		wantExt     string
		wantContent string
	}{
		{
			name: "jpeg",
			encode: func(out *bytes.Buffer) error {
				return jpeg.Encode(out, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil)
			},
			wantExt: "jpg", wantContent: "image/jpeg",
		},
		{
			name: "png",
			encode: func(out *bytes.Buffer) error {
				return png.Encode(out, image.NewRGBA(image.Rect(0, 0, 2, 2)))
			},
			wantExt: "png", wantContent: "image/png",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var data bytes.Buffer
			if err := test.encode(&data); err != nil {
				t.Fatal(err)
			}
			ext, contentType, err := validateProfilePhoto(data.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			if ext != test.wantExt || contentType != test.wantContent {
				t.Fatalf("validateProfilePhoto() = (%q, %q), want (%q, %q)",
					ext, contentType, test.wantExt, test.wantContent)
			}
		})
	}
}

func TestValidateProfilePhotoRejectsInvalidAndOversizedData(t *testing.T) {
	if _, _, err := validateProfilePhoto([]byte("not an image")); err != ErrPhotoInvalid {
		t.Fatalf("invalid image error = %v, want %v", err, ErrPhotoInvalid)
	}
	if _, _, err := validateProfilePhoto(make([]byte, MaxProfilePhotoBytes+1)); err != ErrPhotoTooLarge {
		t.Fatalf("oversized image error = %v, want %v", err, ErrPhotoTooLarge)
	}
}
