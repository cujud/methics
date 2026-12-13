package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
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

func TestIsDeviceOnlineUsesFiveSecondHeartbeatWindow(t *testing.T) {
	now := time.Date(2026, time.December, 11, 3, 0, 0, 0, time.UTC)
	tests := []struct {
		name     string
		lastSeen *time.Time
		want     bool
	}{
		{name: "recent heartbeat", lastSeen: timePointer(now.Add(-4 * time.Second)), want: true},
		{name: "five seconds old", lastSeen: timePointer(now.Add(-5 * time.Second)), want: false},
		{name: "future timestamp", lastSeen: timePointer(now.Add(time.Second)), want: false},
		{name: "never seen", lastSeen: nil, want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isDeviceOnline(test.lastSeen, now); got != test.want {
				t.Fatalf("isDeviceOnline() = %t, want %t", got, test.want)
			}
		})
	}
}

func timePointer(value time.Time) *time.Time {
	return &value
}
