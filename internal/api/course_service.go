package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"dash.algorithmics/internal/security"
)

type courseActor struct {
	Role           string
	UserID         string
	DisplayName    string
	ClassIDs       []string
	StudentClassID string
}

func courseActorForStaff(principal security.Principal) courseActor {
	return courseActor{
		Role: principal.Role, UserID: principal.UserID,
		DisplayName: principal.DisplayName, ClassIDs: principal.ClassIDs,
	}
}

func (s *Server) requestCourseService(
	ctx context.Context,
	method string,
	path string,
	query url.Values,
	body []byte,
	actor courseActor,
) (int, []byte, error) {
	endpoint := strings.TrimRight(s.config.CourseServiceURL, "/") + path
	if encoded := query.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}
	var requestBody io.Reader
	if body != nil {
		requestBody = strings.NewReader(string(body))
	}
	request, err := http.NewRequestWithContext(ctx, method, endpoint, requestBody)
	if err != nil {
		return 0, nil, fmt.Errorf("create course service request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+s.config.CourseServiceToken)
	request.Header.Set("X-Actor-Role", actor.Role)
	request.Header.Set("X-Actor-ID", actor.UserID)
	request.Header.Set("X-Actor-Name", actor.DisplayName)
	request.Header.Set("X-Actor-Class-IDs", strings.Join(actor.ClassIDs, ","))
	request.Header.Set("X-Student-Class-ID", actor.StudentClassID)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := s.courseClient.Do(request)
	if err != nil {
		return 0, nil, fmt.Errorf("request course service: %w", err)
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(response.Body, 2<<20))
	if err != nil {
		return response.StatusCode, nil, fmt.Errorf("read course service response: %w", err)
	}
	return response.StatusCode, payload, nil
}

func (s *Server) proxyCourseService(w http.ResponseWriter, r *http.Request, servicePath string) {
	principal, ok := security.PrincipalFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Autentikasi staf diperlukan.")
		return
	}
	var body []byte
	if r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodDelete {
		var err error
		body, err = io.ReadAll(io.LimitReader(r.Body, (1<<20)+1))
		if err != nil || len(body) > 1<<20 {
			writeError(w, http.StatusBadRequest, "invalid_request", "Permintaan terlalu besar atau tidak dapat dibaca.")
			return
		}
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Parameter permintaan tidak valid.")
		return
	}
	status, payload, err := s.requestCourseService(
		r.Context(), r.Method, servicePath, query, body,
		courseActorForStaff(principal),
	)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "course_service_unavailable", "Layanan mata kuliah sedang tidak tersedia.")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(payload)
}

func (s *Server) courseSchedules(
	ctx context.Context,
	classID string,
	semester string,
	actor courseActor,
) ([]CourseSchedule, error) {
	query := url.Values{}
	if classID != "" {
		query.Set("classId", classID)
	}
	if semester != "" {
		query.Set("semester", semester)
	}
	status, payload, err := s.requestCourseService(ctx, http.MethodGet, "/v1/schedules", query, nil, actor)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("course service returned status %d: %s", status, strings.TrimSpace(string(payload)))
	}
	var result struct {
		Schedules []CourseSchedule `json:"schedules"`
	}
	if err := json.Unmarshal(payload, &result); err != nil {
		return nil, fmt.Errorf("decode course schedules: %w", err)
	}
	if result.Schedules == nil {
		result.Schedules = []CourseSchedule{}
	}
	return result.Schedules, nil
}

func (s *Server) courseSchedule(
	ctx context.Context,
	id string,
	actor courseActor,
) (CourseSchedule, error) {
	path := "/v1/schedules/" + url.PathEscape(id)
	status, payload, err := s.requestCourseService(ctx, http.MethodGet, path, nil, nil, actor)
	if err != nil {
		return CourseSchedule{}, err
	}
	if status != http.StatusOK {
		if status == http.StatusNotFound {
			return CourseSchedule{}, ErrScheduleUnavailable
		}
		return CourseSchedule{}, fmt.Errorf("course service returned status %d: %s", status, strings.TrimSpace(string(payload)))
	}
	var schedule CourseSchedule
	if err := json.Unmarshal(payload, &schedule); err != nil {
		return CourseSchedule{}, fmt.Errorf("decode course schedule: %w", err)
	}
	return schedule, nil
}

func (s *Server) courseOccurrence(
	ctx context.Context,
	id string,
	date string,
	actor courseActor,
) (CourseSchedule, error) {
	query := url.Values{"date": {date}}
	path := "/v1/schedules/" + url.PathEscape(id) + "/occurrence"
	status, payload, err := s.requestCourseService(ctx, http.MethodGet, path, query, nil, actor)
	if err != nil {
		return CourseSchedule{}, err
	}
	if status != http.StatusOK {
		if status == http.StatusNotFound {
			return CourseSchedule{}, ErrScheduleUnavailable
		}
		return CourseSchedule{}, fmt.Errorf("course service returned status %d: %s", status, strings.TrimSpace(string(payload)))
	}
	var schedule CourseSchedule
	if err := json.Unmarshal(payload, &schedule); err != nil {
		return CourseSchedule{}, fmt.Errorf("decode course occurrence: %w", err)
	}
	return schedule, nil
}

func (s *Server) resolveCourseSchedule(
	ctx context.Context,
	deviceID string,
	classID string,
	semester string,
	at string,
) (CourseSchedule, bool, error) {
	query := url.Values{
		"deviceId": {deviceID},
		"semester": {semester},
		"at":       {at},
	}
	if classID != "" {
		query.Set("classId", classID)
	}
	status, payload, err := s.requestCourseService(
		ctx, http.MethodGet, "/v1/resolve", query, nil,
		courseActor{Role: "service"},
	)
	if err != nil {
		return CourseSchedule{}, false, err
	}
	if status != http.StatusOK {
		return CourseSchedule{}, false, fmt.Errorf("course service returned status %d: %s", status, strings.TrimSpace(string(payload)))
	}
	var schedule *CourseSchedule
	if err := json.Unmarshal(payload, &schedule); err != nil {
		return CourseSchedule{}, false, fmt.Errorf("decode resolved course schedule: %w", err)
	}
	if schedule == nil {
		return CourseSchedule{}, false, nil
	}
	return *schedule, true, nil
}
