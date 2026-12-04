package api

import (
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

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
