package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"dash.algorithmics/internal/security"
	"dash.algorithmics/internal/store"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const (
	mobileTimezoneOffset = 8 * 60 * 60
	maxMobileDateRange   = 31
)

var campusLocation = time.FixedZone("WITA", mobileTimezoneOffset)

func (s *Server) MobileHandler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("POST /api/mobile/v1/auth/login",
		security.LoginRateLimit(60, 5*time.Minute)(http.HandlerFunc(s.mobileLogin)))

	protected := http.NewServeMux()
	protected.HandleFunc("GET /api/mobile/v1/me", s.mobileMe)
	protected.HandleFunc("GET /api/mobile/v1/me/photo", s.mobileProfilePhoto)
	protected.HandleFunc("POST /api/mobile/v1/me/photo", s.uploadMobileProfilePhoto)
	protected.HandleFunc("DELETE /api/mobile/v1/me/photo", s.deleteMobileProfilePhoto)
	protected.HandleFunc("POST /api/mobile/v1/auth/logout", s.mobileLogout)
	protected.HandleFunc("GET /api/mobile/v1/home", s.mobileHome)
	protected.HandleFunc("GET /api/mobile/v1/schedule", s.mobileSchedule)
	protected.HandleFunc("GET /api/mobile/v1/attendance", s.mobileAttendance)
	protected.HandleFunc("POST /api/mobile/v1/attendance/qr", s.mobileQRCheckIn)
	protected.HandleFunc("POST /api/mobile/v1/attendance/face", s.mobileFaceCheckIn)
	protected.HandleFunc("POST /api/mobile/v1/attendance/face/verify", s.mobileFaceVerification)
	mux.Handle("/api/mobile/v1/", security.RequireMobileSession(s.db)(protected))
	return mux
}

func (s *Server) mobileLogin(w http.ResponseWriter, r *http.Request) {
	var input struct {
		NIM      string `json:"nim"`
		Password string `json:"password"`
	}
	if err := decodeMobileJSON(w, r, &input, 16<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Kirim NIM dan kata sandi dalam JSON.")
		return
	}
	nim := normalizeNIM(input.NIM)
	if !ValidNIM(nim) || input.Password == "" {
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "NIM atau kata sandi tidak valid.")
		return
	}
	student, err := s.db.AuthenticateStudent(r.Context(), nim, input.Password)
	if errors.Is(err, store.ErrInvalidCredentials) {
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "NIM atau kata sandi tidak valid.")
		return
	}
	if err != nil {
		log.Printf("mobile login: %v", err)
		writeError(w, http.StatusInternalServerError, "database_error", "Login belum dapat diproses.")
		return
	}
	token, expiresAt, err := s.db.CreateMobileSession(r.Context(), student)
	if errors.Is(err, store.ErrInvalidCredentials) {
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "NIM atau kata sandi tidak valid.")
		return
	}
	if err != nil {
		log.Printf("mobile session create: %v", err)
		writeError(w, http.StatusInternalServerError, "session_error", "Sesi login tidak dapat dibuat.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"accessToken": token,
		"tokenType":   "Bearer",
		"expiresAt":   expiresAt.Format(time.RFC3339),
		"student":     map[string]string{"id": student.ID, "nim": student.NIM, "name": student.Name},
	})
}

func (s *Server) setStudentMobilePassword(w http.ResponseWriter, r *http.Request) {
	staff, ok := security.PrincipalFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Autentikasi staf diperlukan.")
		return
	}
	if staff.Role != "administrator" {
		writeError(w, http.StatusForbidden, "forbidden", "Hanya administrator yang dapat mengatur akun mobile.")
		return
	}
	nim := normalizeNIM(r.PathValue("nim"))
	if !ValidNIM(nim) {
		writeError(w, http.StatusBadRequest, "invalid_nim", "NIM harus 1-20 karakter: huruf, angka, titik, garis bawah, atau strip.")
		return
	}
	var input struct {
		Password string `json:"password"`
	}
	if err := decodeMobileJSON(w, r, &input, 16<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Kirim kata sandi dalam JSON.")
		return
	}
	if err := store.ValidateMobilePassword(input.Password); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_password", fmt.Sprintf(
			"Kata sandi harus minimal %d karakter dan maksimal %d byte.", store.MinPasswordLength, store.MaxPasswordLength))
		return
	}
	if err := s.db.SetStudentMobilePassword(r.Context(), nim, input.Password); err != nil {
		switch {
		case errors.Is(err, mongo.ErrNoDocuments):
			writeError(w, http.StatusNotFound, "student_not_found", "Mahasiswa tidak ditemukan.")
		default:
			log.Printf("set mobile password for %s: %v", nim, err)
			writeError(w, http.StatusInternalServerError, "database_error", "Akun mobile tidak dapat disimpan.")
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"nim": nim, "mobileAccountEnabled": true})
}

func (s *Server) disableStudentMobileAccount(w http.ResponseWriter, r *http.Request) {
	staff, ok := security.PrincipalFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Autentikasi staf diperlukan.")
		return
	}
	if staff.Role != "administrator" {
		writeError(w, http.StatusForbidden, "forbidden", "Hanya administrator yang dapat menonaktifkan akun mobile.")
		return
	}
	nim := normalizeNIM(r.PathValue("nim"))
	if !ValidNIM(nim) {
		writeError(w, http.StatusBadRequest, "invalid_nim", "NIM harus 1-20 karakter: huruf, angka, titik, garis bawah, atau strip.")
		return
	}
	if err := s.db.DisableStudentMobileAccount(r.Context(), nim); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			writeError(w, http.StatusNotFound, "student_not_found", "Mahasiswa tidak ditemukan.")
		} else {
			log.Printf("disable mobile account for %s: %v", nim, err)
			writeError(w, http.StatusInternalServerError, "database_error", "Akun mobile tidak dapat dinonaktifkan.")
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"nim": nim, "mobileAccountEnabled": false})
}

func (s *Server) mobileMe(w http.ResponseWriter, r *http.Request) {
	student, ok := security.MobilePrincipalFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Autentikasi mahasiswa diperlukan.")
		return
	}
	var class struct {
		ID   string `bson:"_id"`
		Name string `bson:"name"`
	}
	err := s.db.Collection("classes").FindOne(r.Context(), bson.M{"_id": student.ClassID}).Decode(&class)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		writeError(w, http.StatusInternalServerError, "database_error", "Profil mahasiswa tidak dapat dimuat.")
		return
	}
	if class.Name == "" {
		class.Name = student.ClassID
	}
	photoKey, err := s.db.StudentProfilePhotoKey(r.Context(), student.StudentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database_error", "Profil mahasiswa tidak dapat dimuat.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": student.StudentID, "nim": student.NIM, "name": student.Name,
		"class":   map[string]string{"id": student.ClassID, "name": class.Name},
		"program": class.Name, "hasPhoto": photoKey != "",
	})
}

func (s *Server) mobileLogout(w http.ResponseWriter, r *http.Request) {
	if err := s.db.RevokeMobileSession(r.Context(), bearerToken(r)); err != nil {
		log.Printf("mobile logout: %v", err)
		writeError(w, http.StatusInternalServerError, "database_error", "Sesi tidak dapat diakhiri.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"loggedOut": true})
}

func (s *Server) mobileQRCheckIn(w http.ResponseWriter, r *http.Request) {
	student, ok := security.MobilePrincipalFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Autentikasi mahasiswa diperlukan.")
		return
	}
	frames, fields, err := readMobileFrames(w, r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if len(frames) < s.config.ScanMinMatchFrames {
		writeError(w, http.StatusBadRequest, "insufficient_frames", "Kirim foto wajah tambahan untuk verifikasi.")
		return
	}
	session, err := s.VerifyQR(r.Context(), fields["device_id"], fields["window"], fields["code"])
	if err != nil {
		if errors.Is(err, ErrQRInvalid) || errors.Is(err, ErrQRExpired) || errors.Is(err, ErrUnknownDevice) {
			writeError(w, http.StatusBadRequest, "invalid_qr", "Kode QR tidak valid atau sudah kedaluwarsa. Pindai ulang QR di kelas.")
		} else {
			log.Printf("mobile QR verification: %v", err)
			writeError(w, http.StatusInternalServerError, "qr_verification_failed", "Kode QR belum dapat diperiksa.")
		}
		return
	}
	schedule, err := s.mobileCheckInSchedule(r.Context(), student, fields["schedule_id"])
	if err != nil {
		writeMobileScheduleError(w, err)
		return
	}
	if schedule.DeviceID == "" || schedule.DeviceID != session.DeviceID {
		writeError(w, http.StatusBadRequest, "invalid_qr", "QR ini bukan milik jadwal kuliah yang dipilih.")
		return
	}
	if status, already, err := s.scheduleAttendanceStatus(r.Context(), student.StudentID, schedule.ID); err != nil {
		writeError(w, http.StatusInternalServerError, "database_error", "Status absensi tidak dapat diperiksa.")
		return
	} else if already {
		writeJSON(w, http.StatusOK, map[string]any{
			"result": QRResultAlready, "status": status, "message": "Kehadiran mata kuliah ini sudah tercatat.",
		})
		return
	}
	result, err := s.QRCheckInForSchedule(r.Context(), session, student.NIM, schedule.ID, frames)
	if err != nil {
		writeMobileAttendanceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"result": result.Result, "status": result.Status, "message": result.Message,
		"course": map[string]string{"code": schedule.CourseCode, "name": schedule.Name},
		"room":   schedule.Room, "scannedAt": result.ScannedAt,
	})
}

func (s *Server) mobileFaceCheckIn(w http.ResponseWriter, r *http.Request) {
	student, ok := security.MobilePrincipalFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Autentikasi mahasiswa diperlukan.")
		return
	}
	frames, fields, err := readMobileFrames(w, r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	schedule, err := s.mobileCheckInSchedule(r.Context(), student, fields["schedule_id"])
	if err != nil {
		writeMobileScheduleError(w, err)
		return
	}
	if status, already, err := s.scheduleAttendanceStatus(r.Context(), student.StudentID, schedule.ID); err != nil {
		writeError(w, http.StatusInternalServerError, "database_error", "Status absensi tidak dapat diperiksa.")
		return
	} else if already {
		writeJSON(w, http.StatusOK, map[string]any{
			"result": QRResultAlready, "status": status, "message": "Kehadiran mata kuliah ini sudah tercatat.",
		})
		return
	}
	if _, enrolled, err := s.faceSubject(r.Context(), student.NIM); err != nil {
		writeError(w, http.StatusBadGateway, "verification_unavailable", "Verifikasi wajah sedang tidak tersedia.")
		return
	} else if !enrolled {
		writeError(w, http.StatusUnprocessableEntity, "face_not_enrolled", "Data wajah belum terdaftar. Hubungi administrator kampus.")
		return
	}
	if !s.qrAttempts.allow(student.NIM, time.Now()) {
		writeError(w, http.StatusTooManyRequests, "too_many_attempts", "Terlalu banyak percobaan. Coba lagi 10 menit lagi.")
		return
	}
	if len(frames) < s.config.ScanMinMatchFrames {
		writeError(w, http.StatusBadRequest, "insufficient_frames", "Kirim foto wajah tambahan untuk verifikasi.")
		return
	}
	results, err := s.matchFrames(r.Context(), frames, s.config.ScanMinMatchFrames)
	if err != nil {
		writeMobileAttendanceError(w, err)
		return
	}
	verdict := decideFrames(results, len(frames))
	if verdict.NeedsReview || verdict.StudentNIM != student.NIM || verdict.FramesMatched < s.config.ScanMinMatchFrames {
		writeError(w, http.StatusUnprocessableEntity, "face_mismatch", "Wajah belum dapat diverifikasi. Pastikan wajah terlihat jelas lalu coba lagi.")
		return
	}
	now := time.Now().In(campusLocation)
	status := "Hadir"
	if now.After(scheduleStart(now, schedule).Add(15 * time.Minute)) {
		status = "Terlambat"
	}
	event := bson.M{
		"_id":        fmt.Sprintf("attendance:%s:%s:%s", student.StudentID, schedule.ID, now.Format("2006-01-02")),
		"student_id": student.StudentID, "class_id": student.ClassID, "schedule_id": schedule.ID,
		"attendance_date": now.Format("2006-01-02"), "device_id": schedule.DeviceID,
		"source": "mobile_ar", "scanned_at": now.UTC().Format(time.RFC3339),
		"face_verified": true, "liveness_passed": false, "confidence": verdict.Confidence,
		"status": status, "attendance_status": status, "review_reason": "", "frames_total": verdict.FramesTotal,
		"frames_with_face": verdict.FramesWithFace, "frames_matched": verdict.FramesMatched,
	}
	imageKey := ""
	if s.images != nil && verdict.BestFrame >= 0 && verdict.BestFrame < len(frames) {
		frame := frames[verdict.BestFrame]
		ext, contentType := imageExtension(frame)
		imageKey = s.uploadImage(r.Context(), scanImageKey("mobile-"+schedule.ID, now, ext), contentType, frame)
		if imageKey != "" {
			event["image_key"] = imageKey
		}
	}
	if _, err := s.db.Collection("scan_events").InsertOne(r.Context(), event); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			var existing struct {
				Status           string `bson:"status"`
				AttendanceStatus string `bson:"attendance_status"`
			}
			if lookupErr := s.db.Collection("scan_events").FindOne(r.Context(), bson.M{"_id": event["_id"]}).Decode(&existing); lookupErr != nil {
				writeError(w, http.StatusInternalServerError, "database_error", "Status absensi tidak dapat diperiksa.")
				return
			}
			existingStatus := existing.AttendanceStatus
			if existingStatus == "" {
				existingStatus = existing.Status
			}
			s.deleteImage(r.Context(), imageKey)
			writeJSON(w, http.StatusOK, map[string]any{
				"result": QRResultAlready, "status": existingStatus, "message": "Kehadiran mata kuliah ini sudah tercatat.",
			})
			return
		}
		s.deleteImage(r.Context(), imageKey)
		log.Printf("mobile face check-in for %s: %v", student.NIM, err)
		writeError(w, http.StatusInternalServerError, "attendance_save_failed", "Absensi belum tersimpan. Coba lagi.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"result": strings.ToLower(status), "status": status,
		"message": "Kehadiran berhasil dicatat.", "scannedAt": now.Format(time.RFC3339),
		"course": map[string]string{"code": schedule.CourseCode, "name": schedule.Name},
		"room":   schedule.Room,
	})
}

func (s *Server) mobileCheckInSchedule(ctx context.Context, student security.MobilePrincipal, scheduleID string) (CourseSchedule, error) {
	if scheduleID == "" {
		return CourseSchedule{}, ErrScheduleUnavailable
	}
	var schedule CourseSchedule
	err := s.db.Collection("schedules").FindOne(ctx, bson.M{
		"_id": scheduleID, "class_id": student.ClassID, "active": true,
	}).Decode(&schedule)
	if err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return CourseSchedule{}, ErrScheduleUnavailable
		}
		return CourseSchedule{}, err
	}
	semester, err := currentSemester(ctx, s.db)
	if err != nil {
		return CourseSchedule{}, err
	}
	now := time.Now().In(campusLocation)
	inSemester, err := s.semesterContainsDate(ctx, now)
	if err != nil {
		return CourseSchedule{}, err
	}
	if !inSemester || semester == "" || schedule.Semester != semester ||
		schedule.DayOfWeek != (int(now.Weekday())+6)%7+1 || !inAttendanceWindow(schedule, now) {
		return CourseSchedule{}, ErrScheduleUnavailable
	}
	return schedule, nil
}

func (s *Server) scheduleAttendanceStatus(ctx context.Context, studentID, scheduleID string) (string, bool, error) {
	var attendance struct {
		Status           string `bson:"status"`
		AttendanceStatus string `bson:"attendance_status"`
	}
	err := s.db.Collection("scan_events").FindOne(ctx, bson.M{
		"student_id": studentID, "schedule_id": scheduleID,
		"attendance_date": time.Now().In(campusLocation).Format("2006-01-02"),
		"status":          bson.M{"$in": bson.A{"Hadir", "Terlambat"}},
	}, options.FindOne().SetProjection(bson.M{"status": 1, "attendance_status": 1})).Decode(&attendance)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if attendance.AttendanceStatus != "" {
		attendance.Status = attendance.AttendanceStatus
	}
	return attendance.Status, true, nil
}

func readMobileFrames(w http.ResponseWriter, r *http.Request) ([][]byte, map[string]string, error) {
	controller := http.NewResponseController(w)
	deadline := time.Now().Add(EnrollRequestTimeout)
	_ = controller.SetReadDeadline(deadline)
	_ = controller.SetWriteDeadline(deadline)
	r.Body = http.MaxBytesReader(w, r.Body, 12<<20)
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		return nil, nil, fmt.Errorf("kirim multipart/form-data berisi schedule_id dan 1–3 foto image")
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	headers := r.MultipartForm.File["image"]
	if len(headers) == 0 || len(headers) > MaxQRFrames {
		return nil, nil, fmt.Errorf("kirim 1–%d foto image", MaxQRFrames)
	}
	frames := make([][]byte, 0, len(headers))
	for i, header := range headers {
		file, err := header.Open()
		if err != nil {
			return nil, nil, fmt.Errorf("foto ke-%d tidak dapat dibaca", i+1)
		}
		data, readErr := io.ReadAll(io.LimitReader(file, 4<<20+1))
		closeErr := file.Close()
		if readErr != nil || closeErr != nil || len(data) == 0 || len(data) > 4<<20 {
			return nil, nil, fmt.Errorf("foto ke-%d kosong atau melebihi 4 MB", i+1)
		}
		frames = append(frames, data)
	}
	return frames, map[string]string{
		"schedule_id": strings.TrimSpace(r.FormValue("schedule_id")),
		"device_id":   strings.TrimSpace(r.FormValue("d")),
		"window":      strings.TrimSpace(r.FormValue("w")),
		"code":        strings.TrimSpace(r.FormValue("c")),
	}, nil
}

func writeMobileScheduleError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrScheduleUnavailable) {
		writeError(w, http.StatusConflict, "schedule_unavailable", "Jadwal tidak aktif atau saat ini di luar waktu absensi.")
		return
	}
	log.Printf("mobile schedule check: %v", err)
	writeError(w, http.StatusInternalServerError, "database_error", "Jadwal tidak dapat diperiksa.")
}

func writeMobileAttendanceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalidNIM):
		writeError(w, http.StatusBadRequest, "invalid_nim", "NIM tidak valid.")
	case errors.Is(err, ErrTooManyAttempts):
		writeError(w, http.StatusTooManyRequests, "too_many_attempts", "Terlalu banyak percobaan. Coba lagi 10 menit lagi.")
	case errors.Is(err, ErrStudentNotFound), errors.Is(err, ErrNotEnrolled):
		writeError(w, http.StatusUnprocessableEntity, "student_not_ready", "Akun mahasiswa belum siap untuk absensi. Hubungi administrator.")
	case errors.Is(err, ErrNoFace), errors.Is(err, ErrInvalidImage):
		writeError(w, http.StatusUnprocessableEntity, "invalid_face", "Wajah tidak dapat dibaca. Pastikan wajah terlihat jelas.")
	case errors.Is(err, ErrScheduleUnavailable):
		writeError(w, http.StatusConflict, "schedule_unavailable", "Jadwal tidak aktif atau saat ini di luar waktu absensi.")
	default:
		log.Printf("mobile attendance verification: %v", err)
		writeError(w, http.StatusBadGateway, "verification_unavailable", "Verifikasi absensi sedang tidak tersedia. Coba lagi.")
	}
}

func (s *Server) mobileHome(w http.ResponseWriter, r *http.Request) {
	student, ok := security.MobilePrincipalFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Autentikasi mahasiswa diperlukan.")
		return
	}
	today := time.Now().In(campusLocation)
	schedules, semester, err := s.currentSchedules(r.Context(), student.ClassID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database_error", "Beranda belum dapat dimuat.")
		return
	}
	todaySchedules := occurrencesForDate(schedules, today)
	inSemester, err := s.semesterContainsDate(r.Context(), today)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database_error", "Periode semester belum dapat diperiksa.")
		return
	}
	if !inSemester {
		todaySchedules = []map[string]any{}
	}
	attendance, err := s.attendanceEvents(r.Context(), student.StudentID, schedules, "")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database_error", "Ringkasan kehadiran belum dapat dimuat.")
		return
	}
	applyAttendanceStatus(todaySchedules, attendance)
	stats, err := s.mobileSemesterStats(r.Context(), student.StudentID, schedules, today)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database_error", "Rekap semester belum dapat dimuat.")
		return
	}
	var next map[string]any
	for _, item := range todaySchedules {
		status := item["status"]
		if status == "Akan datang" || status == "Berikutnya" || status == "Sedang berlangsung" {
			next = item
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"date":            today.Format("2006-01-02"),
		"semester":        semester,
		"today":           todaySchedules,
		"nextClass":       next,
		"semesterSummary": stats,
	})
}

func (s *Server) mobileSchedule(w http.ResponseWriter, r *http.Request) {
	student, ok := security.MobilePrincipalFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Autentikasi mahasiswa diperlukan.")
		return
	}
	from, to, err := mobileDateRange(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_date_range", err.Error())
		return
	}
	schedules, semester, err := s.currentSchedules(r.Context(), student.ClassID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database_error", "Jadwal belum dapat dimuat.")
		return
	}
	_, semesterStart, semesterEnd, err := currentSemesterWindow(r.Context(), s.db)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database_error", "Periode semester belum dapat dimuat.")
		return
	}
	items := make([]map[string]any, 0)
	for date := from; !date.After(to); date = date.AddDate(0, 0, 1) {
		inSemester, err := dateInSemesterRange(semesterStart, semesterEnd, date)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "database_error", "Periode semester belum dapat diperiksa.")
			return
		}
		if !inSemester {
			continue
		}
		items = append(items, occurrencesForDate(schedules, date)...)
	}
	attendance, err := s.attendanceEvents(r.Context(), student.StudentID, schedules, "")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database_error", "Status jadwal belum dapat dimuat.")
		return
	}
	applyAttendanceStatus(items, attendance)
	sort.Slice(items, func(i, j int) bool {
		if items[i]["date"] != items[j]["date"] {
			return fmt.Sprint(items[i]["date"]) < fmt.Sprint(items[j]["date"])
		}
		return fmt.Sprint(items[i]["startTime"]) < fmt.Sprint(items[j]["startTime"])
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"semester": semester, "from": from.Format("2006-01-02"),
		"to": to.Format("2006-01-02"), "items": items,
	})
}

func (s *Server) mobileAttendance(w http.ResponseWriter, r *http.Request) {
	student, ok := security.MobilePrincipalFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Autentikasi mahasiswa diperlukan.")
		return
	}
	schedules, semester, err := s.currentSchedules(r.Context(), student.ClassID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database_error", "Riwayat absensi belum dapat dimuat.")
		return
	}
	from, to, err := mobileAttendanceDateRange(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_date_range", err.Error())
		return
	}
	events, err := s.attendanceEvents(r.Context(), student.StudentID, schedules, "")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database_error", "Riwayat absensi belum dapat dimuat.")
		return
	}
	_, semesterStart, semesterEnd, err := currentSemesterWindow(r.Context(), s.db)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database_error", "Periode semester belum dapat dimuat.")
		return
	}
	items := make([]map[string]any, 0)
	for date := from; !date.After(to); date = date.AddDate(0, 0, 1) {
		inSemester, err := dateInSemesterRange(semesterStart, semesterEnd, date)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "database_error", "Periode semester belum dapat diperiksa.")
			return
		}
		if !inSemester {
			continue
		}
		items = append(items, occurrencesForDate(schedules, date)...)
	}
	applyAttendanceStatus(items, events)
	eventByKey := make(map[string]attendanceItem, len(events))
	for _, event := range events {
		key := event.ScheduleID + ":" + event.Date
		if _, exists := eventByKey[key]; !exists {
			eventByKey[key] = event
		}
	}
	scheduleByID := make(map[string]CourseSchedule, len(schedules))
	for _, schedule := range schedules {
		scheduleByID[schedule.ID] = schedule
	}
	filtered := make([]attendanceItem, 0, len(items))
	statusFilter := normalizeAttendanceFilter(r.URL.Query().Get("status"))
	if r.URL.Query().Get("status") != "" && statusFilter == "" {
		writeError(w, http.StatusBadRequest, "invalid_status", "Filter status absensi tidak dikenal.")
		return
	}
	for _, item := range items {
		date := fmt.Sprint(item["date"])
		scheduleID := fmt.Sprint(item["scheduleId"])
		schedule := scheduleByID[scheduleID]
		status := fmt.Sprint(item["status"])
		if statusFilter != "" && status != statusFilter {
			continue
		}
		entry := attendanceItem{
			Date: date, ScheduleID: scheduleID, ClassID: schedule.ClassID,
			CourseCode: fmt.Sprint(item["courseCode"]), CourseName: fmt.Sprint(item["courseName"]),
			Room: fmt.Sprint(item["room"]), Lecturer: fmt.Sprint(item["lecturer"]),
			DayOfWeek: schedule.DayOfWeek, StartTime: fmt.Sprint(item["startTime"]),
			EndTime: fmt.Sprint(item["endTime"]), Status: status, DeviceID: schedule.DeviceID,
		}
		if event, ok := eventByKey[scheduleID+":"+date]; ok {
			entry.ScannedAt, entry.Source, entry.ReviewReason = event.ScannedAt, event.Source, event.ReviewReason
		}
		filtered = append(filtered, entry)
	}
	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].Date != filtered[j].Date {
			return filtered[i].Date > filtered[j].Date
		}
		return filtered[i].StartTime > filtered[j].StartTime
	})
	courseSummary, err := s.mobileCourseSummary(r.Context(), student.StudentID, schedules, time.Now().In(campusLocation))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database_error", "Rekap per mata kuliah belum dapat dimuat.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"semester": semester, "from": from.Format("2006-01-02"),
		"to": to.Format("2006-01-02"), "summaryByCourse": courseSummary, "items": filtered,
	})
}

type attendanceItem struct {
	Date         string `json:"date"`
	ScheduleID   string `json:"scheduleId"`
	CourseCode   string `json:"courseCode"`
	CourseName   string `json:"courseName"`
	ClassID      string `json:"classId"`
	Room         string `json:"room"`
	Lecturer     string `json:"lecturer"`
	DayOfWeek    int    `json:"dayOfWeek"`
	StartTime    string `json:"startTime"`
	EndTime      string `json:"endTime"`
	Status       string `json:"status"`
	DeviceID     string `json:"deviceId"`
	ScannedAt    string `json:"scannedAt,omitempty"`
	Source       string `json:"source,omitempty"`
	ReviewReason string `json:"reviewReason,omitempty"`
}

func (s *Server) currentSchedules(ctx context.Context, classID string) ([]CourseSchedule, string, error) {
	semester, err := currentSemester(ctx, s.db)
	if err != nil || semester == "" {
		return []CourseSchedule{}, semester, err
	}
	cursor, err := s.db.Collection("schedules").Find(ctx,
		bson.M{"class_id": classID, "semester": semester, "active": true},
		options.Find().SetSort(bson.D{{Key: "day_of_week", Value: 1}, {Key: "start_time", Value: 1}}))
	if err != nil {
		return nil, semester, err
	}
	defer cursor.Close(ctx)
	var schedules []CourseSchedule
	if err := cursor.All(ctx, &schedules); err != nil {
		return nil, semester, err
	}
	if schedules == nil {
		schedules = []CourseSchedule{}
	}
	return schedules, semester, nil
}

func occurrencesForDate(schedules []CourseSchedule, date time.Time) []map[string]any {
	localDate := date.In(campusLocation)
	weekday := (int(localDate.Weekday())+6)%7 + 1
	items := make([]map[string]any, 0)
	now := time.Now().In(campusLocation)
	for _, schedule := range schedules {
		if schedule.DayOfWeek != weekday {
			continue
		}
		start, _ := time.ParseInLocation("15:04", schedule.StartTime, campusLocation)
		end, _ := time.ParseInLocation("15:04", schedule.EndTime, campusLocation)
		start = time.Date(localDate.Year(), localDate.Month(), localDate.Day(), start.Hour(), start.Minute(), 0, 0, campusLocation)
		end = time.Date(localDate.Year(), localDate.Month(), localDate.Day(), end.Hour(), end.Minute(), 0, 0, campusLocation)
		status := "Akan datang"
		if localDate.Format("2006-01-02") == now.Format("2006-01-02") {
			switch {
			case now.After(end):
				status = "Tidak hadir"
			case !now.Before(start):
				status = "Sedang berlangsung"
			case now.After(start.Add(-30 * time.Minute)):
				status = "Berikutnya"
			}
		} else if localDate.Before(now) {
			status = "Tidak hadir"
		}
		items = append(items, map[string]any{
			"date": localDate.Format("2006-01-02"), "scheduleId": schedule.ID,
			"courseCode": schedule.CourseCode, "courseName": schedule.Name,
			"classId": schedule.ClassID, "room": schedule.Room, "lecturer": schedule.Lecturer,
			"dayOfWeek": schedule.DayOfWeek, "startTime": schedule.StartTime, "endTime": schedule.EndTime,
			"status": status, "deviceId": schedule.DeviceID,
		})
	}
	return items
}

func (s *Server) attendanceEvents(ctx context.Context, studentID string, schedules []CourseSchedule, statusFilter string) ([]attendanceItem, error) {
	if len(schedules) == 0 {
		return []attendanceItem{}, nil
	}
	ids := make([]string, 0, len(schedules))
	scheduleByID := make(map[string]CourseSchedule, len(schedules))
	for _, schedule := range schedules {
		ids = append(ids, schedule.ID)
		scheduleByID[schedule.ID] = schedule
	}
	filter := bson.M{"student_id": studentID, "schedule_id": bson.M{"$in": ids}}
	if statusFilter != "" && statusFilter != "Semua" {
		status := map[string]string{"Hadir": "Hadir", "Terlambat": "Terlambat", "Tidak hadir": "Tidak hadir"}[statusFilter]
		if status == "" {
			return nil, fmt.Errorf("status filter tidak dikenal")
		}
		filter["status"] = status
	}
	cursor, err := s.db.Collection("scan_events").Find(ctx, filter,
		options.Find().SetSort(bson.D{{Key: "scanned_at", Value: -1}}).SetLimit(500))
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)
	var docs []struct {
		ScheduleID       string `bson:"schedule_id"`
		AttendanceDate   string `bson:"attendance_date"`
		ScannedAt        string `bson:"scanned_at"`
		Status           string `bson:"status"`
		AttendanceStatus string `bson:"attendance_status"`
		Source           string `bson:"source"`
		ReviewReason     string `bson:"review_reason"`
	}
	if err := cursor.All(ctx, &docs); err != nil {
		return nil, err
	}
	result := make([]attendanceItem, 0, len(docs))
	for _, doc := range docs {
		schedule := scheduleByID[doc.ScheduleID]
		date := doc.AttendanceDate
		if date == "" {
			parsed, err := time.Parse(time.RFC3339, doc.ScannedAt)
			if err == nil {
				date = parsed.In(campusLocation).Format("2006-01-02")
			}
		}
		status := doc.AttendanceStatus
		if status == "" {
			status = doc.Status
		}
		if status != "Hadir" && status != "Terlambat" {
			status = "Tidak hadir"
		}
		result = append(result, attendanceItem{
			Date: date, ScheduleID: schedule.ID, ClassID: schedule.ClassID,
			CourseCode: schedule.CourseCode,
			CourseName: schedule.Name, Room: schedule.Room, Lecturer: schedule.Lecturer,
			DayOfWeek: schedule.DayOfWeek, StartTime: schedule.StartTime,
			EndTime: schedule.EndTime, Status: status, DeviceID: schedule.DeviceID,
			ScannedAt: doc.ScannedAt, Source: doc.Source, ReviewReason: doc.ReviewReason,
		})
	}
	return result, nil
}

func applyAttendanceStatus(occurrences []map[string]any, events []attendanceItem) {
	statusByOccurrence := make(map[string]string, len(events))
	for _, event := range events {
		key := event.ScheduleID + ":" + event.Date
		if _, exists := statusByOccurrence[key]; !exists {
			statusByOccurrence[key] = event.Status
		}
	}
	for _, occurrence := range occurrences {
		key := fmt.Sprint(occurrence["scheduleId"]) + ":" + fmt.Sprint(occurrence["date"])
		if status, ok := statusByOccurrence[key]; ok {
			occurrence["status"] = status
		}
	}
}

func decodeMobileJSON(w http.ResponseWriter, r *http.Request, destination any, maxBytes int64) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return fmt.Errorf("request must contain one JSON value")
	}
	return nil
}

func mobileDateRange(r *http.Request) (time.Time, time.Time, error) {
	parse := func(key string, fallback time.Time) (time.Time, error) {
		value := strings.TrimSpace(r.URL.Query().Get(key))
		if value == "" {
			return fallback, nil
		}
		date, err := time.ParseInLocation("2006-01-02", value, campusLocation)
		if err != nil || date.Format("2006-01-02") != value {
			return time.Time{}, fmt.Errorf("parameter %s harus berformat YYYY-MM-DD", key)
		}
		return date, nil
	}
	today := time.Now().In(campusLocation)
	from, err := parse("from", time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, campusLocation))
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	to, err := parse("to", from.AddDate(0, 0, 6))
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	days := int(to.Sub(from).Hours()/24) + 1
	if to.Before(from) || days > maxMobileDateRange {
		return time.Time{}, time.Time{}, fmt.Errorf("rentang tanggal harus 1–%s hari", strconv.Itoa(maxMobileDateRange))
	}
	return from, to, nil
}

func mobileAttendanceDateRange(r *http.Request) (time.Time, time.Time, error) {
	today := time.Now().In(campusLocation)
	first := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, campusLocation)
	if r.URL.Query().Get("from") == "" && r.URL.Query().Get("to") == "" {
		return first, today, nil
	}
	from, to, err := mobileDateRange(r)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	if to.After(today) {
		return time.Time{}, time.Time{}, fmt.Errorf("riwayat absensi hanya tersedia sampai hari ini")
	}
	return from, to, nil
}

func normalizeAttendanceFilter(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "semua", "all":
		return ""
	case "hadir", "present":
		return "Hadir"
	case "terlambat", "late":
		return "Terlambat"
	case "tidak hadir", "tidak_hadir", "absent":
		return "Tidak hadir"
	default:
		return ""
	}
}

func (s *Server) mobileSemesterStats(ctx context.Context, studentID string, schedules []CourseSchedule, today time.Time) (map[string]int, error) {
	_, startDate, endDate, err := currentSemesterWindow(ctx, s.db)
	if err != nil {
		return nil, err
	}
	start, startErr := time.ParseInLocation("2006-01-02", startDate, campusLocation)
	end, endErr := time.ParseInLocation("2006-01-02", endDate, campusLocation)
	if startDate == "" || endDate == "" || startErr != nil || endErr != nil {
		events, err := s.attendanceEvents(ctx, studentID, schedules, "")
		if err != nil {
			return nil, err
		}
		return summarizeAttendanceEvents(events), nil
	}
	if today.Before(start) {
		return summarizeAttendanceEvents(nil), nil
	}
	if end.After(today) {
		end = today
	}
	events, err := s.attendanceEvents(ctx, studentID, schedules, "")
	if err != nil {
		return nil, err
	}
	occurrences := make([]map[string]any, 0)
	for date := start; !date.After(end); date = date.AddDate(0, 0, 1) {
		occurrences = append(occurrences, occurrencesForDate(schedules, date)...)
	}
	applyAttendanceStatus(occurrences, events)
	stats := map[string]int{"hadir": 0, "terlambat": 0, "tidakHadir": 0, "total": 0, "attendanceRate": 0}
	for _, occurrence := range occurrences {
		switch occurrence["status"] {
		case "Hadir":
			stats["hadir"]++
			stats["total"]++
		case "Terlambat":
			stats["terlambat"]++
			stats["total"]++
		case "Tidak hadir":
			stats["tidakHadir"]++
			stats["total"]++
		}
	}
	if stats["total"] > 0 {
		stats["attendanceRate"] = (stats["hadir"] + stats["terlambat"]) * 100 / stats["total"]
	}
	return stats, nil
}

func (s *Server) mobileCourseSummary(ctx context.Context, studentID string, schedules []CourseSchedule, today time.Time) ([]map[string]any, error) {
	_, startDate, endDate, err := currentSemesterWindow(ctx, s.db)
	if err != nil {
		return nil, err
	}
	events, err := s.attendanceEvents(ctx, studentID, schedules, "")
	if err != nil {
		return nil, err
	}
	start, startErr := time.ParseInLocation("2006-01-02", startDate, campusLocation)
	end, endErr := time.ParseInLocation("2006-01-02", endDate, campusLocation)
	occurrences := make([]map[string]any, 0)
	hasTermRange := startDate != "" && endDate != "" && startErr == nil && endErr == nil
	if hasTermRange && !today.Before(start) {
		if end.After(today) {
			end = today
		}
		for date := start; !date.After(end); date = date.AddDate(0, 0, 1) {
			occurrences = append(occurrences, occurrencesForDate(schedules, date)...)
		}
		applyAttendanceStatus(occurrences, events)
	}
	counts := make(map[string]map[string]int, len(schedules))
	for _, schedule := range schedules {
		counts[schedule.ID] = map[string]int{"total": 0, "hadir": 0, "terlambat": 0, "tidakHadir": 0}
	}
	if hasTermRange {
		for _, occurrence := range occurrences {
			id := fmt.Sprint(occurrence["scheduleId"])
			count := counts[id]
			switch occurrence["status"] {
			case "Hadir":
				count["hadir"]++
				count["total"]++
			case "Terlambat":
				count["terlambat"]++
				count["total"]++
			case "Tidak hadir":
				count["tidakHadir"]++
				count["total"]++
			}
		}
	} else {
		for _, event := range events {
			count := counts[event.ScheduleID]
			if count == nil {
				continue
			}
			switch event.Status {
			case "Hadir":
				count["hadir"]++
				count["total"]++
			case "Terlambat":
				count["terlambat"]++
				count["total"]++
			case "Tidak hadir":
				count["tidakHadir"]++
				count["total"]++
			}
		}
	}
	type courseCount struct {
		code, name                 string
		hadir, late, absent, total int
	}
	byCourse := make(map[string]*courseCount, len(schedules))
	for _, schedule := range schedules {
		count := counts[schedule.ID]
		summary := byCourse[schedule.CourseCode]
		if summary == nil {
			summary = &courseCount{code: schedule.CourseCode, name: schedule.Name}
			byCourse[schedule.CourseCode] = summary
		}
		summary.hadir += count["hadir"]
		summary.late += count["terlambat"]
		summary.absent += count["tidakHadir"]
		summary.total += count["total"]
	}
	result := make([]map[string]any, 0, len(byCourse))
	for _, summary := range byCourse {
		rate := 0
		if summary.total > 0 {
			rate = (summary.hadir + summary.late) * 100 / summary.total
		}
		result = append(result, map[string]any{
			"courseCode": summary.code, "courseName": summary.name,
			"hadir": summary.hadir, "terlambat": summary.late,
			"tidakHadir": summary.absent, "total": summary.total, "attendanceRate": rate,
		})
	}
	sort.Slice(result, func(i, j int) bool {
		return fmt.Sprint(result[i]["courseCode"]) < fmt.Sprint(result[j]["courseCode"])
	})
	return result, nil
}

func summarizeAttendanceEvents(events []attendanceItem) map[string]int {
	stats := map[string]int{"hadir": 0, "terlambat": 0, "tidakHadir": 0, "total": 0, "attendanceRate": 0}
	for _, event := range events {
		switch event.Status {
		case "Hadir":
			stats["hadir"]++
		case "Terlambat":
			stats["terlambat"]++
		case "Tidak hadir":
			stats["tidakHadir"]++
		}
	}
	stats["total"] = stats["hadir"] + stats["terlambat"] + stats["tidakHadir"]
	if stats["total"] > 0 {
		stats["attendanceRate"] = (stats["hadir"] + stats["terlambat"]) * 100 / stats["total"]
	}
	return stats
}
