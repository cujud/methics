package api

import (
	"net/http"
	"testing"
)

func TestDescribeActivity(t *testing.T) {
	tests := []struct {
		method   string
		path     string
		resource string
		action   string
	}{
		{http.MethodPost, "/partials/mahasiswa/students", "Mahasiswa", "Menambahkan mahasiswa"},
		{http.MethodDelete, "/api/v1/students/123", "Mahasiswa", "Menghapus mahasiswa"},
		{http.MethodPost, "/partials/kelas", "Kelas", "Menambahkan kelas"},
		{http.MethodDelete, "/api/v1/courses/course-if204", "Mata kuliah", "Menghapus mata kuliah"},
		{http.MethodPut, "/api/v1/schedules/abc", "Jadwal", "Memperbarui jadwal"},
		{http.MethodPost, "/partials/profil", "Profil", "Memperbarui profil"},
		{http.MethodPost, "/partials/mahasiswa/123/face-template", "Template wajah", "Merekam template wajah"},
		{http.MethodDelete, "/partials/mahasiswa/123/face-template", "Template wajah", "Menghapus template wajah"},
		{http.MethodPost, "/api/v1/schedules/abc/reschedule", "Jadwal", "Menjadwalkan ulang jadwal"},
		{http.MethodDelete, "/api/v1/students/123/mobile-account", "Akun mahasiswa", "Menonaktifkan akun mahasiswa"},
	}

	for _, test := range tests {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			resource, action := describeActivity(test.method, test.path)
			if resource != test.resource || action != test.action {
				t.Fatalf("describeActivity() = (%q, %q), want (%q, %q)", resource, action, test.resource, test.action)
			}
		})
	}
}

func TestIsMutation(t *testing.T) {
	for _, test := range []struct {
		method string
		want   bool
	}{
		{http.MethodGet, false},
		{http.MethodPost, true},
		{http.MethodPut, true},
		{http.MethodPatch, true},
		{http.MethodDelete, true},
	} {
		if got := isMutation(test.method); got != test.want {
			t.Errorf("isMutation(%q) = %t, want %t", test.method, got, test.want)
		}
	}
}
