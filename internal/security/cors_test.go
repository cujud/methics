package security

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMobileCORSPreflight(t *testing.T) {
	handler := MobileCORS([]string{"capacitor://localhost"})(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Fatal("preflight should not reach the protected handler")
	}))
	request := httptest.NewRequest(http.MethodOptions, "/api/mobile/v1/auth/login", nil)
	request.Header.Set("Origin", "capacitor://localhost")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNoContent)
	}
	if got := response.Header().Get("Access-Control-Allow-Origin"); got != "capacitor://localhost" {
		t.Fatalf("allow-origin = %q", got)
	}
}

func TestMobileCORSDoesNotAllowUnlistedOrigin(t *testing.T) {
	handler := MobileCORS([]string{"capacitor://localhost"})(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	request := httptest.NewRequest(http.MethodOptions, "/api/mobile/v1/auth/login", nil)
	request.Header.Set("Origin", "https://attacker.example")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("unlisted origin received CORS permission")
	}
}
