package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/bson"
)

func TestFaceResultUpdateDoesNotSetSamePathTwice(t *testing.T) {
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	update := faceResultUpdate(bson.M{
		"scan_id":   "scan-id",
		"device_id": "ESP32-CAM-A1",
		"state":     "hadir",
	}, now)

	set := update["$set"].(bson.M)
	setOnInsert := update["$setOnInsert"].(bson.M)
	for path := range set {
		if _, exists := setOnInsert[path]; exists {
			t.Errorf("update path %q appears in both $set and $setOnInsert", path)
		}
	}
	if setOnInsert["created_at"] != now {
		t.Fatal("$setOnInsert must preserve created_at for new scan documents")
	}
}

func TestValidateFaceResult(t *testing.T) {
	now := time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC)
	nim := "241011001"
	tests := []struct {
		name    string
		input   faceResultPayload
		wantErr bool
	}{
		{
			name: "match",
			input: faceResultPayload{
				ScanID: "4f0c9a1e-7b2d-4c55-9d1e-2a8f3b6c7d90", DeviceID: "ESP32-CAM-A1",
				CapturedAt: now.Format(time.RFC3339), Status: "match", NIM: &nim, ModelID: "test-model", FramesUsed: 3,
			},
		},
		{
			name: "twin includes identified nim",
			input: faceResultPayload{
				ScanID: "4f0c9a1e-7b2d-4c55-9d1e-2a8f3b6c7d90", DeviceID: "ESP32-CAM-A1",
				CapturedAt: now.Format(time.RFC3339), Status: "twin", NIM: &nim, ModelID: "test-model", FramesUsed: 2,
				Candidates: []faceCandidate{{NIM: nim}, {NIM: "241011002"}},
			},
		},
		{
			name: "ambiguous",
			input: faceResultPayload{
				ScanID: "4f0c9a1e-7b2d-4c55-9d1e-2a8f3b6c7d90", DeviceID: "ESP32-CAM-A1",
				CapturedAt: now.Format(time.RFC3339), Status: "ambiguous", ModelID: "test-model", FramesUsed: 1,
				Candidates: []faceCandidate{{NIM: "241011001"}, {NIM: "241011002"}},
			},
		},
		{
			name: "no match",
			input: faceResultPayload{
				ScanID: "4f0c9a1e-7b2d-4c55-9d1e-2a8f3b6c7d90", DeviceID: "ESP32-CAM-A1",
				CapturedAt: now.Format(time.RFC3339), Status: "no_match", ModelID: "test-model", FramesUsed: 4,
			},
		},
		{
			name: "unknown status",
			input: faceResultPayload{
				ScanID: "4f0c9a1e-7b2d-4c55-9d1e-2a8f3b6c7d90", DeviceID: "ESP32-CAM-A1",
				CapturedAt: now.Format(time.RFC3339), Status: "retake", ModelID: "test-model", FramesUsed: 1,
			},
			wantErr: true,
		},
		{
			name: "capture too old",
			input: faceResultPayload{
				ScanID: "4f0c9a1e-7b2d-4c55-9d1e-2a8f3b6c7d90", DeviceID: "ESP32-CAM-A1",
				CapturedAt: now.Add(-asyncScanMaxAge - time.Second).Format(time.RFC3339), Status: "match", NIM: &nim, ModelID: "test-model", FramesUsed: 1,
			},
			wantErr: true,
		},
		{
			name: "duplicate twin candidates",
			input: faceResultPayload{
				ScanID: "4f0c9a1e-7b2d-4c55-9d1e-2a8f3b6c7d90", DeviceID: "ESP32-CAM-A1",
				CapturedAt: now.Format(time.RFC3339), Status: "twin", NIM: &nim, ModelID: "test-model", FramesUsed: 1,
				Candidates: []faceCandidate{{NIM: nim}, {NIM: nim}},
			},
			wantErr: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := validateFaceResult(test.input, now)
			if (err != nil) != test.wantErr {
				t.Fatalf("validateFaceResult() error = %v, wantErr %v", err, test.wantErr)
			}
		})
	}
}

func TestValidNIMMatchesMethicsFaceContract(t *testing.T) {
	for _, nim := range []string{"D121211001", "a", "2026_A-01.x", "12345678901234567890"} {
		if !ValidNIM(nim) {
			t.Errorf("ValidNIM(%q) = false, want true", nim)
		}
	}
	for _, nim := range []string{"", " nim", "NIM WITH SPACE", "NIM/01", "123456789012345678901"} {
		if ValidNIM(nim) {
			t.Errorf("ValidNIM(%q) = true, want false", nim)
		}
	}
}

func TestNormalizeFaceResultNIM(t *testing.T) {
	nim := " d121211001 "
	input := normalizeFaceResult(faceResultPayload{
		ScanID: "4F0C9A1E-7B2D-4C55-9D1E-2A8F3B6C7D90",
		NIM:    &nim, Candidates: []faceCandidate{{NIM: " d121211001 "}},
	})
	if input.ScanID != strings.ToLower(input.ScanID) || *input.NIM != "D121211001" ||
		input.Candidates[0].NIM != "D121211001" {
		t.Fatalf("normalized Face result = %#v", input)
	}
}

func TestVerificationToken(t *testing.T) {
	secret := "this-is-a-test-secret-with-enough-entropy"
	scanID := "4f0c9a1e-7b2d-4c55-9d1e-2a8f3b6c7d90"
	expiresAt := time.Date(2026, 12, 5, 8, 1, 0, 0, time.UTC)
	token := verificationToken(secret, scanID, expiresAt)

	gotID, gotExpiry, err := parseVerificationToken(secret, token, expiresAt.Add(-time.Second))
	if err != nil {
		t.Fatalf("parse valid token: %v", err)
	}
	if gotID != scanID || !gotExpiry.Equal(expiresAt) {
		t.Fatalf("parsed token = (%q, %v), want (%q, %v)", gotID, gotExpiry, scanID, expiresAt)
	}
	if _, _, err := parseVerificationToken(secret, token, expiresAt); err == nil {
		t.Fatal("expected expired token to be rejected")
	}
	if _, _, err := parseVerificationToken(secret+"x", token, expiresAt.Add(-time.Second)); err == nil {
		t.Fatal("expected token with a different signing secret to be rejected")
	}
}

func TestAsyncScanPollResponse(t *testing.T) {
	now := time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC)
	scanID := "4f0c9a1e-7b2d-4c55-9d1e-2a8f3b6c7d90"
	secret := "this-is-a-test-secret-with-enough-entropy"

	pending := asyncScanPollResponse(asyncScanPollEvent{}, scanID, secret, now)
	if pending["state"] != "pending" {
		t.Fatalf("pending state = %v, want pending", pending["state"])
	}

	present := asyncScanPollResponse(asyncScanPollEvent{
		State: "hadir", Status: "Hadir", NIM: "241011001", StudentName: "Budi Santoso",
	}, scanID, secret, now)
	if present["state"] != "hadir" || present["nim"] != "241011001" || present["name"] != "Budi Santoso" {
		t.Fatalf("present response = %#v", present)
	}

	expiresAt := now.Add(verificationQRTimeout).Truncate(time.Second)
	qr := asyncScanPollResponse(asyncScanPollEvent{
		State: "perlu_qr", VerificationExpiresAt: expiresAt,
	}, scanID, secret, now)
	qrURL, ok := qr["qr"].(string)
	if !ok || !strings.HasPrefix(qrURL, "methics://verify?token=") || qr["expires_at"] != expiresAt.Format(time.RFC3339) {
		t.Fatalf("QR response = %#v", qr)
	}

	expired := asyncScanPollResponse(asyncScanPollEvent{
		State: "perlu_qr", VerificationExpiresAt: now,
	}, scanID, secret, now)
	if expired["state"] != "qr_kedaluwarsa" {
		t.Fatalf("expired QR state = %v, want qr_kedaluwarsa", expired["state"])
	}
}

func TestAsyncScanEndpointsRequireTheirServiceTokens(t *testing.T) {
	server := &Server{config: Config{
		FaceServiceToken: "face-service-test-secret",
		DeviceToken:      "device-test-secret",
	}}
	handler := server.DeviceHandler()
	tests := []struct {
		name   string
		method string
		path   string
	}{
		{name: "face callback", method: http.MethodPost, path: "/api/v1/face-results"},
		{name: "device polling", method: http.MethodGet, path: "/api/v1/scans/4f0c9a1e-7b2d-4c55-9d1e-2a8f3b6c7d90"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(test.method, test.path, nil)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want %d", response.Code, http.StatusUnauthorized)
			}
		})
	}
}

func TestValidScanPollSignature(t *testing.T) {
	deviceToken := "device-test-secret"
	scanID := "4f0c9a1e-7b2d-4c55-9d1e-2a8f3b6c7d90"
	deviceID := "ESP32-CAM-A1"
	timestamp := time.Now().UTC().Format(time.RFC3339)
	message := strings.Join([]string{timestamp, http.MethodGet, "/api/v1/scans/" + scanID, deviceID}, "\n")
	mac := hmac.New(sha256.New, []byte(deviceToken))
	_, _ = mac.Write([]byte(message))

	request := httptest.NewRequest(http.MethodGet, "/api/v1/scans/"+scanID, nil)
	request.Header.Set("X-Device-Timestamp", timestamp)
	request.Header.Set("X-Device-Signature", hex.EncodeToString(mac.Sum(nil)))
	server := &Server{config: Config{DeviceToken: deviceToken}}
	if !server.validScanPollSignature(request, scanID, deviceID) {
		t.Fatal("expected current valid signature to pass")
	}

	request.Header.Set("X-Device-Signature", strings.Repeat("0", sha256.Size*2))
	if server.validScanPollSignature(request, scanID, deviceID) {
		t.Fatal("expected altered signature to fail")
	}

	request.Header.Set("X-Device-Timestamp", time.Now().Add(-scanSignatureMaxSkew-time.Second).UTC().Format(time.RFC3339))
	if server.validScanPollSignature(request, scanID, deviceID) {
		t.Fatal("expected stale timestamp to fail")
	}
}
