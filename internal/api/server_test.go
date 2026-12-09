package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStaffHandlerRegistersCourseRouteOnce(t *testing.T) {
	handler := New(nil, Config{}).StaffHandler()
	for _, test := range []struct {
		method     string
		path       string
		wantStatus int
	}{
		{method: http.MethodGet, path: "/api/v1/courses", wantStatus: http.StatusUnauthorized},
		{method: http.MethodPost, path: "/api/v1/courses", wantStatus: http.StatusUnauthorized},
		{method: http.MethodDelete, path: "/api/v1/courses/course-if204", wantStatus: http.StatusUnauthorized},
		{method: http.MethodDelete, path: "/api/v1/students/241011001/face-template", wantStatus: http.StatusForbidden},
	} {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			request := httptest.NewRequest(test.method, test.path, nil)
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("%s %s status = %d, want %d", test.method, test.path, response.Code, test.wantStatus)
			}
		})
	}
}
