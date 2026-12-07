package api

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestAttendanceItemIncludesMobileScheduleFields(t *testing.T) {
	payload, err := json.Marshal(attendanceItem{
		Date: "2026-12-05", ScheduleID: "schedule-1", CourseCode: "IF301",
		CourseName: "Pemrograman Web", ClassID: "IK24-A", Room: "Lab 1",
		Lecturer: "Dosen", DayOfWeek: 6, StartTime: "08:00", EndTime: "09:40",
		Status: "Hadir", DeviceID: "ESP32-QR-A1",
	})
	if err != nil {
		t.Fatal(err)
	}
	var item map[string]any
	if err := json.Unmarshal(payload, &item); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{
		"date", "scheduleId", "courseCode", "courseName", "classId", "room",
		"lecturer", "dayOfWeek", "startTime", "endTime", "status", "deviceId",
	} {
		if _, ok := item[field]; !ok {
			t.Errorf("attendance response missing mobile schedule field %q", field)
		}
	}
}

func TestInAttendanceWindowBoundaries(t *testing.T) {
	schedule := CourseSchedule{StartTime: "10:00", EndTime: "11:00"}
	tests := []struct {
		name string
		now  time.Time
		want bool
	}{
		{"before opening", time.Date(2026, 12, 1, 9, 49, 59, 0, campusLocation), false},
		{"at opening", time.Date(2026, 12, 1, 9, 50, 0, 0, campusLocation), true},
		{"at closing", time.Date(2026, 12, 1, 11, 15, 0, 0, campusLocation), true},
		{"after closing", time.Date(2026, 12, 1, 11, 15, 1, 0, campusLocation), false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := inAttendanceWindow(schedule, test.now); got != test.want {
				t.Fatalf("inAttendanceWindow() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestMobileDateRangeLimits(t *testing.T) {
	tests := []struct {
		name    string
		from    string
		to      string
		wantErr bool
	}{
		{"31 days", "2026-12-01", "2026-12-31", false},
		{"32 days", "2026-12-01", "2027-01-01", true},
		{"reverse range", "2026-12-10", "2026-12-01", true},
		{"invalid date", "2026-02-30", "2026-03-01", true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest("GET", "/api/mobile/v1/schedule", nil)
			query := url.Values{"from": {test.from}, "to": {test.to}}
			request.URL.RawQuery = query.Encode()
			_, _, err := mobileDateRange(request)
			if (err != nil) != test.wantErr {
				t.Fatalf("mobileDateRange() error = %v, wantErr %v", err, test.wantErr)
			}
		})
	}
}

func TestApplyAttendanceStatusOverridesScheduledStatus(t *testing.T) {
	occurrences := []map[string]any{
		{"scheduleId": "s1", "date": "2026-12-01", "status": "Tidak hadir"},
		{"scheduleId": "s2", "date": "2026-12-01", "status": "Tidak hadir"},
	}
	applyAttendanceStatus(occurrences, []attendanceItem{{
		ScheduleID: "s1", Date: "2026-12-01", Status: "Terlambat",
	}})
	if got := occurrences[0]["status"]; got != "Terlambat" {
		t.Fatalf("status = %v, want Terlambat", got)
	}
	if got := occurrences[1]["status"]; got != "Tidak hadir" {
		t.Fatalf("unrelated status = %v, want Tidak hadir", got)
	}
}

func TestRescheduledOccurrenceMovesWithoutChangingRecurringSchedule(t *testing.T) {
	schedule := CourseSchedule{
		ID: "schedule-1", CourseCode: "SC", Name: "Sistem Cerdas",
		ClassID: "IK24-A", DayOfWeek: 1, StartTime: "07:30", EndTime: "09:00",
		Changes: []ScheduleChange{{
			OriginalDate: "2026-12-07", NewDate: "2026-12-08", Reason: "Dosen berhalangan",
		}},
	}

	originalDate, _ := time.ParseInLocation("2006-01-02", "2026-12-07", campusLocation)
	if items := occurrencesForDate([]CourseSchedule{schedule}, originalDate); len(items) != 0 {
		t.Fatalf("original occurrence count = %d, want 0", len(items))
	}

	rescheduledDate, _ := time.ParseInLocation("2006-01-02", "2026-12-08", campusLocation)
	items := occurrencesForDate([]CourseSchedule{schedule}, rescheduledDate)
	if len(items) != 1 {
		t.Fatalf("rescheduled occurrence count = %d, want 1", len(items))
	}
	if items[0]["date"] != "2026-12-08" || items[0]["originalDate"] != "2026-12-07" ||
		items[0]["dayOfWeek"] != 2 || items[0]["rescheduled"] != true {
		t.Fatalf("rescheduled occurrence fields = %#v", items[0])
	}

	nextWeek, _ := time.ParseInLocation("2006-01-02", "2026-12-14", campusLocation)
	if items := occurrencesForDate([]CourseSchedule{schedule}, nextWeek); len(items) != 1 {
		t.Fatalf("next week's recurring occurrence count = %d, want 1", len(items))
	}
}

func TestNormalizeAttendanceFilter(t *testing.T) {
	tests := map[string]string{
		"Semua": "", "hadir": "Hadir", "late": "Terlambat",
		"tidak_hadir": "Tidak hadir", "invalid": "",
	}
	for input, want := range tests {
		if got := normalizeAttendanceFilter(input); got != want {
			t.Errorf("normalizeAttendanceFilter(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestDateInSemesterRangeIsInclusive(t *testing.T) {
	date := time.Date(2026, 12, 1, 0, 0, 0, 0, campusLocation)
	tests := []struct {
		name string
		date time.Time
		want bool
	}{
		{"start boundary", date, true},
		{"end boundary", date.AddDate(0, 0, 30), true},
		{"before semester", date.AddDate(0, 0, -1), false},
		{"after semester", date.AddDate(0, 0, 31), false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := dateInSemesterRange("2026-12-01", "2026-12-31", test.date)
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Fatalf("dateInSemesterRange() = %v, want %v", got, test.want)
			}
		})
	}
	if _, err := dateInSemesterRange("bad", "2026-12-31", date); err == nil {
		t.Fatal("invalid semester range should fail")
	}
}
