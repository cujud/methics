package store

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateMobilePassword(t *testing.T) {
	tests := []struct {
		name     string
		password string
		wantErr  bool
	}{
		{"too short", strings.Repeat("a", MinPasswordLength-1), true},
		{"minimum length", strings.Repeat("a", MinPasswordLength), false},
		{"maximum byte length", strings.Repeat("a", MaxPasswordLength), false},
		{"too many bytes", strings.Repeat("a", MaxPasswordLength+1), true},
		{"too few multibyte characters", strings.Repeat("é", MinPasswordLength/2), true},
		{"multibyte exceeds byte limit", strings.Repeat("é", MaxPasswordLength/2+1), true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := ValidateMobilePassword(test.password)
			if errors.Is(err, ErrInvalidMobilePassword) != test.wantErr {
				t.Fatalf("ValidateMobilePassword() error = %v, wantErr %v", err, test.wantErr)
			}
		})
	}
}
