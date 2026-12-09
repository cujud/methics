package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dash.algorithmics/internal/api"
)

func TestLogsFragmentRendersDashboardActivities(t *testing.T) {
	partials, err := NewPartials(nil, filepath.Join("..", "..", "views"))
	if err != nil {
		t.Fatal(err)
	}

	var output bytes.Buffer
	data := logsFragmentData{
		Activities: []api.ActivityEvent{{
			ActorName:  "Admin",
			ActorRole:  "administrator",
			Action:     "Menambahkan mahasiswa",
			Resource:   "Mahasiswa",
			StatusCode: 201,
			CreatedAt:  time.Date(2026, time.December, 9, 12, 30, 0, 0, time.UTC),
		}},
	}
	if err := partials.templates.ExecuteTemplate(&output, "logs_fragment", data); err != nil {
		t.Fatal(err)
	}

	for _, expected := range []string{"Aktivitas dashboard", "Admin", "Menambahkan mahasiswa", "Mahasiswa", "201"} {
		if !strings.Contains(output.String(), expected) {
			t.Errorf("logs fragment does not contain %q", expected)
		}
	}
}

func TestPartialsRegistersDeleteFaceEnrollment(t *testing.T) {
	partials, err := NewPartials(nil, filepath.Join("..", "..", "views"))
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodDelete, "/partials/mahasiswa/241011001/face-template", nil)
	response := httptest.NewRecorder()

	partials.Handler().ServeHTTP(response, request)

	if response.Code != http.StatusUnauthorized {
		t.Fatalf("DELETE face enrollment status = %d, want %d", response.Code, http.StatusUnauthorized)
	}
}

func TestMahasiswaEnrollmentActionsRemainAvailable(t *testing.T) {
	partials, err := NewPartials(nil, filepath.Join("..", "..", "views"))
	if err != nil {
		t.Fatal(err)
	}

	render := func(enrolled bool) string {
		t.Helper()
		data := mahasiswaFragmentData{
			Role:                    "administrator",
			FaceEnrollmentAvailable: true,
			Rows: []mahasiswaRow{{
				StudentNIM:          "241011001",
				StudentName:         "Mahasiswa",
				ClassID:             "IK24-A",
				ClassName:           "Ilmu Komputer A",
				FaceEnrollmentKnown: true,
				FaceEnrolled:        enrolled,
			}},
		}
		var output bytes.Buffer
		if err := partials.templates.ExecuteTemplate(&output, "mahasiswa_fragment", data); err != nil {
			t.Fatal(err)
		}
		return output.String()
	}

	enrolled := render(true)
	if !strings.Contains(enrolled, "Enroll ulang") || !strings.Contains(enrolled, `hx-delete="/partials/mahasiswa/241011001/face-template"`) {
		t.Fatal("enrolled student should offer both reenrollment and enrollment deletion")
	}
	notEnrolled := render(false)
	if !strings.Contains(notEnrolled, "Enroll wajah") || strings.Contains(notEnrolled, `hx-delete="/partials/mahasiswa/241011001/face-template"`) {
		t.Fatal("unenrolled student should offer enrollment without the delete action")
	}
}
