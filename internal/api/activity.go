package api

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"dash.algorithmics/internal/security"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type ActivityEvent struct {
	ActorName  string    `bson:"actor_name"`
	ActorRole  string    `bson:"actor_role"`
	Action     string    `bson:"action"`
	Resource   string    `bson:"resource"`
	Method     string    `bson:"method"`
	StatusCode int       `bson:"status_code"`
	CreatedAt  time.Time `bson:"created_at"`
}

// AuditMutations records staff dashboard changes without storing request bodies,
// which may contain passwords or other sensitive values.
func (s *Server) AuditMutations(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isMutation(r.Method) {
			next.ServeHTTP(w, r)
			return
		}

		principal, authenticated := security.PrincipalFromContext(r.Context())
		recorder := &activityResponseWriter{ResponseWriter: w}
		next.ServeHTTP(recorder, r)
		if !authenticated {
			return
		}

		resource, action := describeActivity(r.Method, r.URL.Path)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, err := s.db.Collection("dashboard_activity").InsertOne(ctx, bson.M{
			"actor_id":    principal.UserID,
			"actor_name":  principal.DisplayName,
			"actor_role":  principal.Role,
			"action":      action,
			"resource":    resource,
			"method":      r.Method,
			"status_code": recorder.statusCode(),
			"created_at":  time.Now().UTC(),
		})
		if err != nil {
			log.Printf("record dashboard activity: %v", err)
		}
	})
}

func (s *Server) DashboardActivities(ctx context.Context, role, userID string) ([]ActivityEvent, error) {
	filter := bson.M{}
	if role != "administrator" {
		filter["actor_id"] = userID
	}
	cursor, err := s.db.Collection("dashboard_activity").Find(ctx, filter,
		options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}}).SetLimit(200))
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	var events []ActivityEvent
	if err := cursor.All(ctx, &events); err != nil {
		return nil, err
	}
	return events, nil
}

func isMutation(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func describeActivity(method, path string) (resource, action string) {
	path = strings.ToLower(path)
	switch {
	case strings.Contains(path, "/face-template"):
		if method == http.MethodDelete {
			return "Template wajah", "Menghapus template wajah"
		}
		return "Template wajah", "Merekam template wajah"
	case strings.Contains(path, "/face/models/download"):
		return "Model wajah", "Mengunduh model wajah"
	case strings.Contains(path, "/face/models/switch"):
		return "Model wajah", "Mengganti model wajah"
	case strings.Contains(path, "/schedules/") && strings.Contains(path, "/reschedule"):
		return "Jadwal", "Menjadwalkan ulang jadwal"
	case strings.Contains(path, "/mobile-account"):
		if method == http.MethodDelete {
			return "Akun mahasiswa", "Menonaktifkan akun mahasiswa"
		}
		return "Akun mahasiswa", "Mengatur akun mahasiswa"
	}

	switch {
	case strings.Contains(path, "/face/models"):
		resource = "Verifikasi wajah"
	case strings.Contains(path, "/students"), strings.Contains(path, "/mahasiswa"):
		resource = "Mahasiswa"
	case strings.Contains(path, "/classes"), strings.Contains(path, "/kelas"):
		resource = "Kelas"
	case strings.Contains(path, "/staff"), strings.Contains(path, "/lecturers"), strings.Contains(path, "/akses"):
		resource = "Pengguna"
	case strings.Contains(path, "/courses"):
		resource = "Mata kuliah"
	case strings.Contains(path, "/schedules"):
		resource = "Jadwal"
	case strings.Contains(path, "/academic"):
		resource = "Pengaturan akademik"
	case strings.Contains(path, "/profil"):
		resource = "Profil"
	default:
		resource = "Dashboard"
	}

	switch method {
	case http.MethodPost:
		switch resource {
		case "Verifikasi wajah":
			action = "Memperbarui verifikasi wajah"
		case "Profil":
			action = "Memperbarui profil"
		default:
			action = "Menambahkan " + strings.ToLower(resource)
		}
	case http.MethodPut, http.MethodPatch:
		action = "Memperbarui " + strings.ToLower(resource)
	case http.MethodDelete:
		action = "Menghapus " + strings.ToLower(resource)
	default:
		action = "Mengubah " + strings.ToLower(resource)
	}
	return resource, action
}

type activityResponseWriter struct {
	http.ResponseWriter
	written int
}

func (w *activityResponseWriter) WriteHeader(statusCode int) {
	if w.written != 0 {
		return
	}
	w.written = statusCode
	w.ResponseWriter.WriteHeader(statusCode)
}

func (w *activityResponseWriter) Write(body []byte) (int, error) {
	if w.written == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(body)
}

func (w *activityResponseWriter) statusCode() int {
	if w.written == 0 {
		return http.StatusOK
	}
	return w.written
}

func (w *activityResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
