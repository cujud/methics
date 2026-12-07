package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStaffHandlerRegistersCourseRouteOnce(t *testing.T) {
	handler := New(nil, Config{}).StaffHandler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/courses", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusUnauthorized {
		t.Fatalf("GET /api/v1/courses status = %d, want %d", response.Code, http.StatusUnauthorized)
	}
}
