package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"dash.algorithmics/internal/security"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type CourseSchedule struct {
	ID         string `bson:"_id" json:"id"`
	CourseCode string `bson:"course_code" json:"courseCode"`
	Name       string `bson:"name" json:"name"`
	ClassID    string `bson:"class_id" json:"classId"`
	Room       string `bson:"room" json:"room"`
	Lecturer   string `bson:"lecturer" json:"lecturer"`
	DayOfWeek  int    `bson:"day_of_week" json:"dayOfWeek"`
	StartTime  string `bson:"start_time" json:"startTime"`
	EndTime    string `bson:"end_time" json:"endTime"`
	Semester   string `bson:"semester" json:"semester"`
	DeviceID   string `bson:"device_id,omitempty" json:"deviceId,omitempty"`
	Active     bool   `bson:"active" json:"active"`
}

type scheduleInput struct {
	CourseCode string `json:"courseCode"`
	Name       string `json:"name"`
	ClassID    string `json:"classId"`
	Room       string `json:"room"`
	Lecturer   string `json:"lecturer"`
	DayOfWeek  int    `json:"dayOfWeek"`
	StartTime  string `json:"startTime"`
	EndTime    string `json:"endTime"`
	Semester   string `json:"semester"`
	DeviceID   string `json:"deviceId"`
	Active     *bool  `json:"active"`
}

var courseCodePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,23}$`)

func (s *Server) scheduleList(w http.ResponseWriter, r *http.Request) {
	staff, ok := security.PrincipalFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Autentikasi staf diperlukan.")
		return
	}
	filter := bson.M{}
	if semester := strings.TrimSpace(r.URL.Query().Get("semester")); semester != "" {
		filter["semester"] = semester
	}
	if active := r.URL.Query().Get("active"); active != "" {
		filter["active"] = active != "false"
	}
	if staff.Role == "dosen" {
		if len(staff.ClassIDs) == 0 {
			writeJSON(w, http.StatusOK, map[string]any{"schedules": []CourseSchedule{}})
			return
		}
		filter["class_id"] = bson.M{"$in": staff.ClassIDs}
	}
	cursor, err := s.db.Collection("schedules").Find(r.Context(), filter,
		options.Find().SetSort(bson.D{{Key: "day_of_week", Value: 1}, {Key: "start_time", Value: 1}}))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database_error", "Gagal memuat jadwal.")
		return
	}
	defer cursor.Close(r.Context())
	var schedules []CourseSchedule
	if err := cursor.All(r.Context(), &schedules); err != nil {
		writeError(w, http.StatusInternalServerError, "database_error", "Gagal membaca jadwal.")
		return
	}
	if schedules == nil {
		schedules = []CourseSchedule{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"schedules": schedules})
}

func (s *Server) createSchedule(w http.ResponseWriter, r *http.Request) {
	staff, ok := security.PrincipalFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Autentikasi staf diperlukan.")
		return
	}
	input, err := readScheduleInput(w, r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_schedule", err.Error())
		return
	}
	schedule, err := s.normalizeSchedule(r.Context(), input, staff.Role, staff.ClassIDs)
	if err != nil {
		s.scheduleError(w, err)
		return
	}
	schedule.ID, err = newScheduleID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "id_generation_failed", "Jadwal tidak dapat dibuat.")
		return
	}
	schedule.Active = true
	if input.Active != nil {
		schedule.Active = *input.Active
	}
	if err := s.scheduleConflict(r.Context(), schedule); err != nil {
		s.scheduleError(w, err)
		return
	}
	if _, err := s.db.Collection("schedules").InsertOne(r.Context(), schedule); err != nil {
		writeError(w, http.StatusInternalServerError, "database_error", "Jadwal tidak dapat disimpan.")
		return
	}
	writeJSON(w, http.StatusCreated, schedule)
}

func (s *Server) updateSchedule(w http.ResponseWriter, r *http.Request) {
	staff, ok := security.PrincipalFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Autentikasi staf diperlukan.")
		return
	}
	input, err := readScheduleInput(w, r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_schedule", err.Error())
		return
	}
	schedule, err := s.normalizeSchedule(r.Context(), input, staff.Role, staff.ClassIDs)
	if err != nil {
		s.scheduleError(w, err)
		return
	}
	schedule.ID = r.PathValue("id")
	var existing CourseSchedule
	if err := s.db.Collection("schedules").FindOne(r.Context(), bson.M{"_id": schedule.ID}).Decode(&existing); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			writeError(w, http.StatusNotFound, "schedule_not_found", "Jadwal tidak ditemukan.")
		} else {
			writeError(w, http.StatusInternalServerError, "database_error", "Jadwal tidak dapat diperiksa.")
		}
		return
	}
	if staff.Role != "administrator" && (staff.Role != "dosen" || !containsClassID(staff.ClassIDs, existing.ClassID)) {
		writeError(w, http.StatusForbidden, "forbidden", "Anda tidak memiliki izin mengelola jadwal ini.")
		return
	}
	if input.Active != nil {
		schedule.Active = *input.Active
	} else {
		schedule.Active = existing.Active
	}
	if err := s.scheduleConflict(r.Context(), schedule); err != nil {
		s.scheduleError(w, err)
		return
	}
	result, err := s.db.Collection("schedules").ReplaceOne(r.Context(),
		bson.M{"_id": schedule.ID}, schedule)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database_error", "Jadwal tidak dapat diperbarui.")
		return
	}
	if result.MatchedCount == 0 {
		writeError(w, http.StatusNotFound, "schedule_not_found", "Jadwal tidak ditemukan.")
		return
	}
	writeJSON(w, http.StatusOK, schedule)
}

func (s *Server) scheduleConflict(ctx context.Context, schedule CourseSchedule) error {
	if !schedule.Active {
		return nil
	}
	cursor, err := s.db.Collection("schedules").Find(ctx, bson.M{
		"class_id": schedule.ClassID, "semester": schedule.Semester,
		"day_of_week": schedule.DayOfWeek, "active": true,
	})
	if err != nil {
		return err
	}
	defer cursor.Close(ctx)
	var existing []CourseSchedule
	if err := cursor.All(ctx, &existing); err != nil {
		return err
	}
	for _, item := range existing {
		if item.ID == schedule.ID {
			continue
		}
		if item.StartTime < schedule.EndTime && schedule.StartTime < item.EndTime {
			return errScheduleConflict
		}
	}
	return nil
}

func (s *Server) deleteSchedule(w http.ResponseWriter, r *http.Request) {
	staff, ok := security.PrincipalFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Autentikasi staf diperlukan.")
		return
	}
	id := r.PathValue("id")
	var existing CourseSchedule
	if err := s.db.Collection("schedules").FindOne(r.Context(), bson.M{"_id": id}).Decode(&existing); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			writeError(w, http.StatusNotFound, "schedule_not_found", "Jadwal tidak ditemukan.")
			return
		}
		writeError(w, http.StatusInternalServerError, "database_error", "Jadwal tidak dapat diperiksa.")
		return
	}
	if staff.Role != "administrator" && (staff.Role != "dosen" || !containsClassID(staff.ClassIDs, existing.ClassID)) {
		writeError(w, http.StatusForbidden, "forbidden", "Anda tidak memiliki izin mengelola jadwal ini.")
		return
	}
	if _, err := s.db.Collection("schedules").DeleteOne(r.Context(), bson.M{"_id": id}); err != nil {
		writeError(w, http.StatusInternalServerError, "database_error", "Jadwal tidak dapat dihapus.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
}

func (s *Server) normalizeSchedule(ctx context.Context, input scheduleInput, role string, classIDs []string) (CourseSchedule, error) {
	input.CourseCode = strings.TrimSpace(input.CourseCode)
	input.Name = strings.TrimSpace(input.Name)
	input.ClassID = strings.ToUpper(strings.TrimSpace(input.ClassID))
	input.Room = strings.TrimSpace(input.Room)
	input.Lecturer = strings.TrimSpace(input.Lecturer)
	input.Semester = strings.TrimSpace(input.Semester)
	input.DeviceID = strings.TrimSpace(input.DeviceID)
	if role != "administrator" && (role != "dosen" || !containsClassID(classIDs, input.ClassID)) {
		return CourseSchedule{}, errScheduleForbidden
	}
	if !courseCodePattern.MatchString(input.CourseCode) || input.Name == "" || len(input.Name) > 120 ||
		input.Room == "" || len(input.Room) > 120 || input.Lecturer == "" || len(input.Lecturer) > 120 ||
		input.Semester == "" || len(input.Semester) > 40 || input.DayOfWeek < 1 || input.DayOfWeek > 7 {
		return CourseSchedule{}, errInvalidSchedule
	}
	start, startErr := time.Parse("15:04", input.StartTime)
	end, endErr := time.Parse("15:04", input.EndTime)
	if startErr != nil || endErr != nil || !start.Before(end) {
		return CourseSchedule{}, errInvalidSchedule
	}
	input.StartTime, input.EndTime = start.Format("15:04"), end.Format("15:04")
	if err := s.db.Collection("classes").FindOne(ctx, bson.M{"_id": input.ClassID}).Err(); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return CourseSchedule{}, errScheduleClass
		}
		return CourseSchedule{}, err
	}
	if input.DeviceID != "" {
		if err := s.db.Collection("devices").FindOne(ctx, bson.M{"_id": input.DeviceID}).Err(); err != nil {
			if errors.Is(err, mongo.ErrNoDocuments) {
				return CourseSchedule{}, errScheduleDevice
			}
			return CourseSchedule{}, err
		}
	}
	return CourseSchedule{
		CourseCode: input.CourseCode, Name: input.Name, ClassID: input.ClassID,
		Room: input.Room, Lecturer: input.Lecturer, DayOfWeek: input.DayOfWeek,
		StartTime: input.StartTime, EndTime: input.EndTime, Semester: input.Semester,
		DeviceID: input.DeviceID,
	}, nil
}

func readScheduleInput(w http.ResponseWriter, r *http.Request) (scheduleInput, error) {
	var input scheduleInput
	if err := decodeMobileJSON(w, r, &input, 1<<20); err != nil {
		return scheduleInput{}, fmt.Errorf("kirim data jadwal JSON yang valid")
	}
	return input, nil
}

var (
	errInvalidSchedule     = errors.New("data jadwal tidak valid; periksa mata kuliah, kelas, hari, waktu, semester, ruang, dan dosen")
	errScheduleForbidden   = errors.New("Anda tidak memiliki izin mengelola jadwal kelas ini")
	errScheduleClass       = errors.New("kelas tidak ditemukan")
	errScheduleDevice      = errors.New("perangkat QR tidak ditemukan")
	errScheduleConflict    = errors.New("jadwal bertabrakan dengan mata kuliah lain di kelas ini")
	ErrScheduleUnavailable = errors.New("jadwal tidak aktif atau bukan waktu absensi")
)

func (s *Server) scheduleError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errInvalidSchedule), errors.Is(err, errScheduleClass), errors.Is(err, errScheduleDevice):
		writeError(w, http.StatusBadRequest, "invalid_schedule", err.Error())
	case errors.Is(err, errScheduleForbidden):
		writeError(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, errScheduleConflict):
		writeError(w, http.StatusConflict, "schedule_conflict", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "database_error", "Jadwal tidak dapat disimpan.")
	}
}

func newScheduleID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(value[:]), nil
}

func scheduleStart(date time.Time, schedule CourseSchedule) time.Time {
	start, _ := time.ParseInLocation("15:04", schedule.StartTime, campusLocation)
	return time.Date(date.Year(), date.Month(), date.Day(), start.Hour(), start.Minute(), 0, 0, campusLocation)
}

func scheduleEnd(date time.Time, schedule CourseSchedule) time.Time {
	end, _ := time.ParseInLocation("15:04", schedule.EndTime, campusLocation)
	return time.Date(date.Year(), date.Month(), date.Day(), end.Hour(), end.Minute(), 0, 0, campusLocation)
}

func inAttendanceWindow(schedule CourseSchedule, now time.Time) bool {
	now = now.In(campusLocation)
	return !now.Before(scheduleStart(now, schedule).Add(-10*time.Minute)) &&
		!now.After(scheduleEnd(now, schedule).Add(15*time.Minute))
}

func (s *Server) scheduleForScan(ctx context.Context, classID, deviceID string, scannedAt time.Time) (CourseSchedule, bool, error) {
	semester, err := currentSemester(ctx, s.db)
	if err != nil || semester == "" {
		return CourseSchedule{}, false, err
	}
	localTime := scannedAt.In(campusLocation)
	inSemester, err := s.semesterContainsDate(ctx, localTime)
	if err != nil || !inSemester {
		return CourseSchedule{}, false, err
	}
	weekday := (int(localTime.Weekday())+6)%7 + 1
	cursor, err := s.db.Collection("schedules").Find(ctx, bson.M{
		"class_id": classID, "device_id": deviceID, "semester": semester,
		"day_of_week": weekday, "active": true,
	})
	if err != nil {
		return CourseSchedule{}, false, err
	}
	defer cursor.Close(ctx)
	var schedules []CourseSchedule
	if err := cursor.All(ctx, &schedules); err != nil {
		return CourseSchedule{}, false, err
	}
	for _, schedule := range schedules {
		if !localTime.Before(scheduleStart(localTime, schedule).Add(-10*time.Minute)) &&
			!localTime.After(scheduleEnd(localTime, schedule).Add(15*time.Minute)) {
			return schedule, true, nil
		}
	}
	return CourseSchedule{}, false, nil
}

func (s *Server) semesterContainsDate(ctx context.Context, date time.Time) (bool, error) {
	_, startDate, endDate, err := currentSemesterWindow(ctx, s.db)
	if err != nil {
		return false, err
	}
	return dateInSemesterRange(startDate, endDate, date)
}

func dateInSemesterRange(startDate, endDate string, date time.Time) (bool, error) {
	if startDate == "" && endDate == "" {
		return true, nil
	}
	start, startErr := time.Parse("2006-01-02", startDate)
	end, endErr := time.Parse("2006-01-02", endDate)
	if startErr != nil || endErr != nil || end.Before(start) {
		return false, errors.New("active semester date range is invalid")
	}
	day := date.In(campusLocation).Format("2006-01-02")
	return day >= startDate && day <= endDate, nil
}

func currentSemester(ctx context.Context, db interface {
	Collection(string) *mongo.Collection
}) (string, error) {
	var setting struct {
		Value string `bson:"value"`
	}
	err := db.Collection("academic_settings").FindOne(ctx, bson.M{"_id": "current_semester"}).Decode(&setting)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return "", nil
	}
	return setting.Value, err
}

func (s *Server) getCurrentSemester(w http.ResponseWriter, r *http.Request) {
	semester, start, end, err := currentSemesterWindow(r.Context(), s.db)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database_error", "Semester aktif tidak dapat dibaca.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"semester": semester, "startDate": start, "endDate": end})
}

func (s *Server) setCurrentSemester(w http.ResponseWriter, r *http.Request) {
	staff, ok := security.PrincipalFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Autentikasi staf diperlukan.")
		return
	}
	if staff.Role != "administrator" {
		writeError(w, http.StatusForbidden, "forbidden", "Hanya administrator yang dapat mengubah semester aktif.")
		return
	}
	var input struct {
		Semester  string `json:"semester"`
		StartDate string `json:"startDate"`
		EndDate   string `json:"endDate"`
	}
	if err := decodeMobileJSON(w, r, &input, 4096); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_semester", "Kirim pengaturan semester dalam JSON.")
		return
	}
	start, startErr := time.Parse("2006-01-02", input.StartDate)
	end, endErr := time.Parse("2006-01-02", input.EndDate)
	if strings.TrimSpace(input.Semester) == "" || len(input.Semester) > 40 ||
		startErr != nil || endErr != nil || end.Before(start) ||
		end.Sub(start) > 366*24*time.Hour {
		writeError(w, http.StatusBadRequest, "invalid_semester", "Nama semester dan rentang tanggal YYYY-MM-DD wajib valid (maksimal 366 hari).")
		return
	}
	input.Semester = strings.TrimSpace(input.Semester)
	_, err := s.db.Collection("academic_settings").UpdateOne(r.Context(),
		bson.M{"_id": "current_semester"},
		bson.M{"$set": bson.M{
			"value": input.Semester, "start_date": input.StartDate, "end_date": input.EndDate,
			"updated_at": time.Now().UTC(),
		}},
		options.Update().SetUpsert(true))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database_error", "Semester aktif tidak dapat disimpan.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"semester": input.Semester, "startDate": input.StartDate, "endDate": input.EndDate,
	})
}

func currentSemesterWindow(ctx context.Context, db interface {
	Collection(string) *mongo.Collection
}) (string, string, string, error) {
	var setting struct {
		Value     string `bson:"value"`
		StartDate string `bson:"start_date"`
		EndDate   string `bson:"end_date"`
	}
	err := db.Collection("academic_settings").FindOne(ctx, bson.M{"_id": "current_semester"}).Decode(&setting)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return "", "", "", nil
	}
	return setting.Value, setting.StartDate, setting.EndDate, err
}
