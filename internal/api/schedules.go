package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"dash.algorithmics/internal/security"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type CourseSchedule struct {
	ID         string           `json:"id" bson:"_id"`
	CourseCode string           `json:"courseCode" bson:"course_code"`
	Name       string           `json:"name" bson:"name"`
	ClassID    string           `json:"classId" bson:"class_id"`
	Room       string           `json:"room" bson:"room"`
	Lecturer   string           `json:"lecturer" bson:"lecturer"`
	LecturerID string           `json:"lecturerId,omitempty" bson:"lecturer_id,omitempty"`
	DayOfWeek  int              `json:"dayOfWeek" bson:"day_of_week"`
	StartTime  string           `json:"startTime" bson:"start_time"`
	EndTime    string           `json:"endTime" bson:"end_time"`
	Semester   string           `json:"semester" bson:"semester"`
	DeviceID   string           `json:"deviceId,omitempty" bson:"device_id,omitempty"`
	Active     bool             `json:"active" bson:"active"`
	Changes    []ScheduleChange `json:"changes,omitempty" bson:"-"`
}

type ScheduleChange struct {
	ID            string `json:"id"`
	ScheduleID    string `json:"scheduleId"`
	OriginalDate  string `json:"originalDate"`
	NewDate       string `json:"newDate"`
	Reason        string `json:"reason"`
	ChangedBy     string `json:"changedBy"`
	ChangedByName string `json:"changedByName"`
	CreatedAt     string `json:"createdAt"`
}

func (s *Server) scheduleList(w http.ResponseWriter, r *http.Request) {
	s.proxyCourseService(w, r, "/v1/schedules")
}

func (s *Server) courseList(w http.ResponseWriter, r *http.Request) {
	s.proxyCourseService(w, r, "/v1/courses")
}

func (s *Server) createCourse(w http.ResponseWriter, r *http.Request) {
	s.proxyCourseService(w, r, "/v1/courses")
}

func (s *Server) deleteCourse(w http.ResponseWriter, r *http.Request) {
	s.proxyCourseService(w, r, "/v1/courses/"+r.PathValue("id"))
}

func (s *Server) createSchedule(w http.ResponseWriter, r *http.Request) {
	s.proxyCourseService(w, r, "/v1/schedules")
}

func (s *Server) updateSchedule(w http.ResponseWriter, r *http.Request) {
	s.proxyCourseService(w, r, "/v1/schedules/"+r.PathValue("id"))
}

func (s *Server) deleteSchedule(w http.ResponseWriter, r *http.Request) {
	s.proxyCourseService(w, r, "/v1/schedules/"+r.PathValue("id"))
}

func (s *Server) rescheduleOccurrence(w http.ResponseWriter, r *http.Request) {
	s.proxyCourseService(w, r, "/v1/schedules/"+r.PathValue("id")+"/reschedule")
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
	inSemester, err := s.semesterContainsDate(ctx, scannedAt.In(campusLocation))
	if err != nil || !inSemester {
		return CourseSchedule{}, false, err
	}
	return s.resolveCourseSchedule(
		ctx, deviceID, classID, semester, scannedAt.Format(time.RFC3339),
	)
}

var ErrScheduleUnavailable = errors.New("jadwal tidak aktif atau bukan waktu absensi")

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

func currentSemester(ctx context.Context, db interface {
	Collection(string) *mongo.Collection
}) (string, error) {
	semester, _, _, err := currentSemesterWindow(ctx, db)
	return semester, err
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

func (s *Server) semesterContainsDate(ctx context.Context, date time.Time) (bool, error) {
	_, startDate, endDate, err := currentSemesterWindow(ctx, s.db)
	if err != nil {
		return false, err
	}
	return dateInSemesterRange(startDate, endDate, date)
}

func (s *Server) currentSchedules(ctx context.Context, classID string) ([]CourseSchedule, string, error) {
	semester, err := currentSemester(ctx, s.db)
	if err != nil || semester == "" {
		return []CourseSchedule{}, semester, err
	}
	schedules, err := s.courseSchedules(ctx, classID, semester, courseActor{
		Role: "student", StudentClassID: classID,
	})
	return schedules, semester, err
}

func occurrencesForDate(schedules []CourseSchedule, date time.Time) []map[string]any {
	localDate := date.In(campusLocation)
	dateString := localDate.Format("2006-01-02")
	weekday := (int(localDate.Weekday())+6)%7 + 1
	items := make([]map[string]any, 0)
	now := time.Now().In(campusLocation)
	for _, schedule := range schedules {
		rescheduled := false
		originalMoved := false
		originalDate := dateString
		reason := ""
		for _, change := range schedule.Changes {
			if change.OriginalDate == dateString {
				originalMoved = true
			}
			if change.NewDate == dateString {
				rescheduled = true
				originalDate = change.OriginalDate
				reason = change.Reason
			}
		}
		if !rescheduled {
			if originalMoved || schedule.DayOfWeek != weekday {
				continue
			}
		}
		occurrenceDay := weekday
		start, _ := time.ParseInLocation("15:04", schedule.StartTime, campusLocation)
		end, _ := time.ParseInLocation("15:04", schedule.EndTime, campusLocation)
		start = time.Date(localDate.Year(), localDate.Month(), localDate.Day(), start.Hour(), start.Minute(), 0, 0, campusLocation)
		end = time.Date(localDate.Year(), localDate.Month(), localDate.Day(), end.Hour(), end.Minute(), 0, 0, campusLocation)
		status := "Akan datang"
		if dateString == now.Format("2006-01-02") {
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
		item := map[string]any{
			"date": dateString, "scheduleId": schedule.ID,
			"courseCode": schedule.CourseCode, "courseName": schedule.Name,
			"classId": schedule.ClassID, "room": schedule.Room, "lecturer": schedule.Lecturer,
			"dayOfWeek": occurrenceDay, "startTime": schedule.StartTime, "endTime": schedule.EndTime,
			"status": status, "deviceId": schedule.DeviceID,
		}
		if rescheduled {
			item["rescheduled"] = true
			item["originalDate"] = originalDate
			item["rescheduleReason"] = reason
		}
		items = append(items, item)
	}
	return items
}
