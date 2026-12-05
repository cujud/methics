package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"dash.algorithmics/internal/security"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const (
	asyncScanMaxAge       = 24 * time.Hour
	asyncScanFutureDrift  = 5 * time.Minute
	verificationQRTimeout = 60 * time.Second
)

var scanIDPattern = regexp.MustCompile(`^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$`)

var errVerificationExpired = errors.New("QR kedaluwarsa")

type faceResultPayload struct {
	ScanID                     string          `json:"scan_id"`
	DeviceID                   string          `json:"device_id"`
	CapturedAt                 string          `json:"captured_at"`
	Status                     string          `json:"status"`
	NIM                        *string         `json:"nim"`
	Similarity                 *float64        `json:"similarity"`
	Candidates                 []faceCandidate `json:"candidates"`
	NeedsSecondaryVerification bool            `json:"needs_secondary_verification"`
	ModelID                    string          `json:"model_id"`
	FramesUsed                 int             `json:"frames_used"`
}

type faceResultData struct {
	capturedAt time.Time
}

func normalizeFaceResult(input faceResultPayload) faceResultPayload {
	input.ScanID = strings.ToLower(strings.TrimSpace(input.ScanID))
	input.DeviceID = strings.TrimSpace(input.DeviceID)
	input.Status = strings.TrimSpace(input.Status)
	if input.NIM != nil {
		nim := normalizeNIM(*input.NIM)
		input.NIM = &nim
	}
	for i := range input.Candidates {
		input.Candidates[i].NIM = normalizeNIM(input.Candidates[i].NIM)
	}
	return input
}

func validateFaceResult(input faceResultPayload, now time.Time) (faceResultData, error) {
	input = normalizeFaceResult(input)
	if !scanIDPattern.MatchString(input.ScanID) {
		return faceResultData{}, errors.New("scan_id must be a UUID")
	}
	if input.DeviceID == "" || len(input.DeviceID) > 64 || strings.ContainsAny(input.DeviceID, "\r\n") {
		return faceResultData{}, errors.New("device_id is invalid")
	}
	capturedAt, err := time.Parse(time.RFC3339, input.CapturedAt)
	if err != nil {
		return faceResultData{}, errors.New("captured_at must use RFC 3339")
	}
	if capturedAt.After(now.Add(asyncScanFutureDrift)) || capturedAt.Before(now.Add(-asyncScanMaxAge)) {
		return faceResultData{}, errors.New("captured_at is outside the accepted time window")
	}
	if input.FramesUsed < 1 || input.FramesUsed > 4 {
		return faceResultData{}, errors.New("frames_used must be between 1 and 4")
	}
	if strings.TrimSpace(input.ModelID) == "" || len(input.ModelID) > 256 {
		return faceResultData{}, errors.New("model_id is required and must be at most 256 characters")
	}
	if input.Similarity != nil && (*input.Similarity < 0 || *input.Similarity > 1) {
		return faceResultData{}, errors.New("similarity must be between 0 and 1")
	}

	switch input.Status {
	case "match":
		if input.NIM == nil || !ValidNIM(strings.TrimSpace(*input.NIM)) {
			return faceResultData{}, errors.New("match requires a valid nim")
		}
		if len(input.Candidates) != 0 {
			return faceResultData{}, errors.New("match must not include candidates")
		}
	case "twin":
		if input.NIM == nil || !ValidNIM(strings.TrimSpace(*input.NIM)) || len(input.Candidates) < 2 {
			return faceResultData{}, errors.New("twin requires a nim and at least two candidates")
		}
	case "ambiguous":
		if input.NIM != nil || len(input.Candidates) < 2 {
			return faceResultData{}, errors.New("ambiguous requires a null nim and at least two candidates")
		}
	case "no_match":
		if input.NIM != nil || len(input.Candidates) != 0 {
			return faceResultData{}, errors.New("no_match must not include a nim or candidates")
		}
	default:
		return faceResultData{}, errors.New("status must be match, twin, ambiguous, or no_match")
	}

	seenCandidates := make(map[string]struct{}, len(input.Candidates))
	for _, candidate := range input.Candidates {
		nim := normalizeNIM(candidate.NIM)
		if !ValidNIM(nim) {
			return faceResultData{}, errors.New("candidate nim is invalid")
		}
		if _, exists := seenCandidates[nim]; exists {
			return faceResultData{}, errors.New("candidate nims must be unique")
		}
		seenCandidates[nim] = struct{}{}
		if candidate.Similarity != nil && (*candidate.Similarity < 0 || *candidate.Similarity > 1) {
			return faceResultData{}, errors.New("candidate similarity must be between 0 and 1")
		}
	}
	if input.Status == "twin" {
		if _, ok := seenCandidates[normalizeNIM(*input.NIM)]; !ok {
			return faceResultData{}, errors.New("twin nim must be included in candidates")
		}
	}
	return faceResultData{capturedAt: capturedAt}, nil
}

func (s *Server) receiveFaceResult(w http.ResponseWriter, r *http.Request) {
	if !secureEqual(bearerToken(r), s.config.FaceServiceToken) || s.config.FaceServiceToken == "" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Autentikasi methics-face diperlukan.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	decoder := json.NewDecoder(r.Body)
	var input faceResultPayload
	if err := decoder.Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Payload hasil scan tidak valid.")
		return
	}
	input = normalizeFaceResult(input)
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid_request", "Payload hasil scan harus berisi satu objek JSON.")
		return
	}
	validated, err := validateFaceResult(input, time.Now())
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_result", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if err := s.db.Collection("devices").FindOne(ctx, bson.M{"_id": input.DeviceID}).Err(); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			writeError(w, http.StatusUnprocessableEntity, "device_not_registered", "Perangkat scan tidak terdaftar.")
			return
		}
		log.Printf("face result device lookup %s: %v", input.DeviceID, err)
		writeError(w, http.StatusInternalServerError, "database_error", "Hasil scan belum dapat disimpan.")
		return
	}

	event, err := s.buildAsyncScanEvent(ctx, input, validated.capturedAt)
	if err != nil {
		log.Printf("build async scan event %s: %v", input.ScanID, err)
		writeError(w, http.StatusInternalServerError, "database_error", "Hasil scan belum dapat diproses.")
		return
	}
	event["scan_id"] = input.ScanID
	event["device_id"] = input.DeviceID
	event["source"] = "face_async"
	event["captured_at"] = validated.capturedAt.UTC()
	event["scanned_at"] = validated.capturedAt.UTC().Format(time.RFC3339)
	event["face_status"] = input.Status
	event["similarity"] = input.Similarity
	event["model_id"] = input.ModelID
	event["frames_used"] = input.FramesUsed
	event["callback_received"] = true
	event["updated_at"] = time.Now().UTC()

	filter := bson.M{
		"_id": "scan:" + input.ScanID, "device_id": input.DeviceID,
		"callback_received": bson.M{"$ne": true},
	}
	update := bson.M{
		"$set":   event,
		"$unset": bson.M{"pending_expires_at": ""},
		"$setOnInsert": bson.M{
			"scan_id": input.ScanID, "device_id": input.DeviceID, "created_at": time.Now().UTC(),
		},
	}
	_, err = s.db.Collection("scan_events").UpdateOne(ctx, filter, update, options.Update().SetUpsert(true))
	if mongo.IsDuplicateKeyError(err) && event["attendance_key"] != nil {
		delete(event, "attendance_key")
		delete(event, "attendance_status")
		event["state"] = "sudah_absen"
		event["status"] = "Sudah absen"
		event["message"] = "Kehadiran untuk jadwal ini sudah tercatat."
		event["review_reason"] = "attendance_already_exists"
		update["$set"] = event
		_, err = s.db.Collection("scan_events").UpdateOne(ctx, filter, update, options.Update().SetUpsert(true))
	}
	if err != nil {
		if mongo.IsDuplicateKeyError(err) {
			writeError(w, http.StatusConflict, "duplicate_scan", "Hasil untuk scan_id ini sudah diterima atau perangkat tidak cocok.")
			return
		}
		log.Printf("save face result %s: %v", input.ScanID, err)
		writeError(w, http.StatusInternalServerError, "database_error", "Hasil scan belum dapat disimpan.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) buildAsyncScanEvent(ctx context.Context, input faceResultPayload, capturedAt time.Time) (bson.M, error) {
	if input.Status == "no_match" {
		return bson.M{
			"state": "tidak_dikenali", "status": "Ditolak",
			"message": "Wajah tidak dikenali.", "review_reason": "face_no_match",
		}, nil
	}

	schedule, found, err := s.scheduleForDeviceAt(ctx, input.DeviceID, capturedAt)
	if err != nil {
		return nil, err
	}
	if !found {
		return bson.M{
			"state": "bukan_jadwal", "status": "Perlu ditinjau",
			"message":       "Tidak ada jadwal aktif untuk perangkat ini.",
			"review_reason": "schedule_unavailable",
		}, nil
	}

	event := bson.M{
		"class_id": schedule.ClassID, "schedule_id": schedule.ID,
		"course_code": schedule.CourseCode, "course_name": schedule.Name,
		"room": schedule.Room, "attendance_date": capturedAt.In(campusLocation).Format("2006-01-02"),
		"liveness_passed": false,
	}
	if input.Status == "match" {
		var student struct {
			ID      string `bson:"_id"`
			NIM     string `bson:"nim"`
			Name    string `bson:"name"`
			ClassID string `bson:"class_id"`
		}
		nim := normalizeNIM(*input.NIM)
		err := s.db.Collection("students").FindOne(ctx, bson.M{"nim": nim}).Decode(&student)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return bson.M{
				"state": "mahasiswa_tidak_terdaftar", "status": "Perlu ditinjau",
				"message":       "Mahasiswa tidak terdaftar di sistem.",
				"review_reason": "student_not_registered", "nim": nim,
			}, nil
		}
		if err != nil {
			return nil, err
		}
		event["nim"] = student.NIM
		event["student_id"] = student.ID
		event["student_name"] = student.Name
		if student.ClassID != schedule.ClassID {
			event["state"] = "bukan_peserta_kelas"
			event["status"] = "Perlu ditinjau"
			event["message"] = "Mahasiswa bukan peserta kelas pada perangkat ini."
			event["review_reason"] = "student_class_mismatch"
			return event, nil
		}
		date := capturedAt.In(campusLocation).Format("2006-01-02")
		alreadyPresent, err := s.attendanceExists(ctx, student.ID, schedule.ID, date)
		if err != nil {
			return nil, err
		}
		if alreadyPresent {
			event["state"] = "sudah_absen"
			event["status"] = "Sudah absen"
			event["message"] = "Kehadiran untuk jadwal ini sudah tercatat."
			event["review_reason"] = "attendance_already_exists"
			return event, nil
		}
		status := "Hadir"
		if capturedAt.In(campusLocation).After(scheduleStart(capturedAt.In(campusLocation), schedule).Add(15 * time.Minute)) {
			status = "Terlambat"
		}
		event["state"] = strings.ToLower(status)
		event["status"] = status
		event["attendance_status"] = status
		event["attendance_key"] = attendanceKey(student.ID, schedule.ID, date)
		event["message"] = "Absen tercatat."
		event["face_verified"] = true
		event["review_reason"] = ""
		return event, nil
	}

	candidateNIMs := make([]string, 0, len(input.Candidates))
	for _, candidate := range input.Candidates {
		candidateNIMs = append(candidateNIMs, normalizeNIM(candidate.NIM))
	}
	cursor, err := s.db.Collection("students").Find(ctx,
		bson.M{"nim": bson.M{"$in": candidateNIMs}, "class_id": schedule.ClassID},
		options.Find().SetProjection(bson.M{"nim": 1}))
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)
	var classStudents []struct {
		NIM string `bson:"nim"`
	}
	if err := cursor.All(ctx, &classStudents); err != nil {
		return nil, err
	}
	inClass := make(map[string]struct{}, len(classStudents))
	for _, student := range classStudents {
		inClass[student.NIM] = struct{}{}
	}
	candidates := make([]string, 0, len(classStudents))
	for _, nim := range candidateNIMs {
		if _, ok := inClass[nim]; ok {
			candidates = append(candidates, nim)
		}
	}
	if len(candidates) == 0 {
		event["state"] = "bukan_peserta_kelas"
		event["status"] = "Perlu ditinjau"
		event["message"] = "Tidak ada kandidat yang terdaftar di kelas ini."
		event["review_reason"] = "no_candidate_in_class"
		return event, nil
	}
	expiresAt := time.Now().UTC().Add(verificationQRTimeout).Truncate(time.Second)
	event["state"] = "perlu_qr"
	event["status"] = "Perlu ditinjau"
	event["message"] = "Wajah belum dapat dipastikan. Silakan scan QR."
	event["review_reason"] = "secondary_verification_required"
	event["candidate_nims"] = candidates
	event["verification_expires_at"] = expiresAt
	event["verification_used"] = false
	event["face_verified"] = false
	return event, nil
}

func (s *Server) scheduleForDeviceAt(ctx context.Context, deviceID string, scannedAt time.Time) (CourseSchedule, bool, error) {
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
		"device_id": deviceID, "semester": semester, "day_of_week": weekday, "active": true,
	})
	if err != nil {
		return CourseSchedule{}, false, err
	}
	defer cursor.Close(ctx)
	var schedules []CourseSchedule
	if err := cursor.All(ctx, &schedules); err != nil {
		return CourseSchedule{}, false, err
	}
	var matched *CourseSchedule
	for i := range schedules {
		if localTime.Before(scheduleStart(localTime, schedules[i]).Add(-10*time.Minute)) ||
			localTime.After(scheduleEnd(localTime, schedules[i]).Add(15*time.Minute)) {
			continue
		}
		if matched != nil {
			return CourseSchedule{}, false, nil
		}
		matched = &schedules[i]
	}
	if matched == nil {
		return CourseSchedule{}, false, nil
	}
	return *matched, true, nil
}

func (s *Server) attendanceExists(ctx context.Context, studentID, scheduleID, date string) (bool, error) {
	count, err := s.db.Collection("scan_events").CountDocuments(ctx, bson.M{
		"student_id": studentID, "schedule_id": scheduleID, "attendance_date": date,
		"status": bson.M{"$in": bson.A{"Hadir", "Terlambat"}},
	})
	return count > 0, err
}

func attendanceKey(studentID, scheduleID, date string) string {
	return fmt.Sprintf("%s:%s:%s", studentID, scheduleID, date)
}

type asyncScanPollEvent struct {
	DeviceID              string    `bson:"device_id"`
	State                 string    `bson:"state"`
	Status                string    `bson:"status"`
	Message               string    `bson:"message"`
	NIM                   string    `bson:"nim"`
	StudentName           string    `bson:"student_name"`
	VerificationExpiresAt time.Time `bson:"verification_expires_at"`
}

func asyncScanPollResponse(event asyncScanPollEvent, scanID, secret string, now time.Time) map[string]any {
	state := event.State
	if state == "" {
		state = "pending"
	}
	response := map[string]any{"state": state, "message": event.Message}
	if event.NIM != "" {
		response["nim"] = event.NIM
	}
	if event.StudentName != "" {
		response["name"] = event.StudentName
	}
	if event.Status != "" {
		response["status"] = event.Status
	}
	if state == "perlu_qr" {
		if !now.Before(event.VerificationExpiresAt) {
			response["state"] = "qr_kedaluwarsa"
			response["message"] = "QR kedaluwarsa. Silakan absen ulang."
		} else {
			token := verificationToken(secret, scanID, event.VerificationExpiresAt)
			response["qr"] = "methics://verify?token=" + token
			response["expires_at"] = event.VerificationExpiresAt.Format(time.RFC3339)
		}
	}
	return response
}

func (s *Server) getAsyncScan(w http.ResponseWriter, r *http.Request) {
	if !s.validDeviceToken(r) {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Token perangkat tidak valid.")
		return
	}
	requestScanID := strings.TrimSpace(r.PathValue("scan_id"))
	scanID := strings.ToLower(requestScanID)
	deviceID := strings.TrimSpace(r.Header.Get("X-Device-Id"))
	if !scanIDPattern.MatchString(scanID) || deviceID == "" || len(deviceID) > 64 {
		writeError(w, http.StatusBadRequest, "invalid_request", "scan_id dan header X-Device-Id wajib valid.")
		return
	}
	if !s.validScanPollSignature(r, requestScanID, deviceID) {
		writeError(w, http.StatusUnauthorized, "invalid_signature", "Tanda tangan atau waktu request perangkat tidak valid.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if err := s.db.Collection("devices").FindOne(ctx, bson.M{"_id": deviceID}).Err(); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			writeError(w, http.StatusForbidden, "device_not_registered", "Perangkat tidak terdaftar.")
			return
		}
		log.Printf("poll scan device lookup %s: %v", deviceID, err)
		writeError(w, http.StatusInternalServerError, "database_error", "Status scan belum dapat dimuat.")
		return
	}

	now := time.Now().UTC()
	_, err := s.db.Collection("scan_events").UpdateOne(ctx, bson.M{"_id": "scan:" + scanID},
		bson.M{"$setOnInsert": bson.M{
			"scan_id": scanID, "device_id": deviceID, "state": "pending",
			"status": "Memverifikasi...", "message": "Hasil scan sedang diproses.",
			"created_at": now, "pending_expires_at": now.Add(asyncScanMaxAge),
		}}, options.Update().SetUpsert(true))
	if err != nil {
		if mongo.IsDuplicateKeyError(err) {
			writeError(w, http.StatusNotFound, "scan_not_found", "Scan tidak ditemukan untuk perangkat ini.")
			return
		}
		log.Printf("create pending scan %s: %v", scanID, err)
		writeError(w, http.StatusInternalServerError, "database_error", "Status scan belum dapat dimuat.")
		return
	}
	var event asyncScanPollEvent
	err = s.db.Collection("scan_events").FindOne(ctx, bson.M{"_id": "scan:" + scanID}).Decode(&event)
	if err != nil {
		log.Printf("read scan result %s: %v", scanID, err)
		writeError(w, http.StatusInternalServerError, "database_error", "Status scan belum dapat dimuat.")
		return
	}
	if event.DeviceID != deviceID {
		writeError(w, http.StatusNotFound, "scan_not_found", "Scan tidak ditemukan untuk perangkat ini.")
		return
	}
	writeJSON(w, http.StatusOK, asyncScanPollResponse(event, scanID, s.config.FaceServiceToken, now))
}

func (s *Server) validScanPollSignature(r *http.Request, scanID, deviceID string) bool {
	timestamp := strings.TrimSpace(r.Header.Get("X-Device-Timestamp"))
	requestTime, err := time.Parse(time.RFC3339, timestamp)
	if err != nil || time.Since(requestTime) > scanSignatureMaxSkew || time.Until(requestTime) > scanSignatureMaxSkew {
		return false
	}
	message := strings.Join([]string{
		timestamp, http.MethodGet, "/api/v1/scans/" + scanID, deviceID,
	}, "\n")
	mac := hmac.New(sha256.New, []byte(s.config.DeviceToken))
	_, _ = mac.Write([]byte(message))
	expected := hex.EncodeToString(mac.Sum(nil))
	provided := strings.TrimSpace(r.Header.Get("X-Device-Signature"))
	return len(provided) == len(expected) && hmac.Equal([]byte(provided), []byte(expected))
}

func verificationToken(secret, scanID string, expiresAt time.Time) string {
	expires := expiresAt.Unix()
	message := fmt.Sprintf("methics-face-verify\n%s\n%d", scanID, expires)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(message))
	payload := fmt.Sprintf("%s.%d.%s", scanID, expires, base64.RawURLEncoding.EncodeToString(mac.Sum(nil)))
	return base64.RawURLEncoding.EncodeToString([]byte(payload))
}

func parseVerificationToken(secret, token string, now time.Time) (string, time.Time, error) {
	if len(token) > 512 {
		return "", time.Time{}, errors.New("QR tidak valid")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return "", time.Time{}, errors.New("QR tidak valid")
	}
	parts := strings.Split(string(decoded), ".")
	if len(parts) != 3 || !scanIDPattern.MatchString(parts[0]) {
		return "", time.Time{}, errors.New("QR tidak valid")
	}
	expires, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || expires <= 0 {
		return "", time.Time{}, errors.New("QR tidak valid")
	}
	expiresAt := time.Unix(expires, 0).UTC()
	expected := verificationToken(secret, parts[0], expiresAt)
	if !secureEqual(expected, token) {
		return "", time.Time{}, errors.New("QR tidak valid")
	}
	if !now.Before(expiresAt) {
		return "", expiresAt, errVerificationExpired
	}
	return parts[0], expiresAt, nil
}

func (s *Server) mobileFaceVerification(w http.ResponseWriter, r *http.Request) {
	student, ok := security.MobilePrincipalFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Sesi mahasiswa diperlukan.")
		return
	}
	var input struct {
		Token string `json:"token"`
	}
	if err := decodeMobileJSON(w, r, &input, 16<<10); err != nil || strings.TrimSpace(input.Token) == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "Kirim token QR dalam JSON.")
		return
	}
	scanID, expiresAt, err := parseVerificationToken(s.config.FaceServiceToken, strings.TrimSpace(input.Token), time.Now())
	if err != nil {
		if errors.Is(err, errVerificationExpired) {
			writeError(w, http.StatusGone, "qr_expired", "QR kedaluwarsa. Silakan absen ulang.")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_qr", "QR verifikasi tidak valid.")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var event struct {
		DeviceID              string    `bson:"device_id"`
		State                 string    `bson:"state"`
		ClassID               string    `bson:"class_id"`
		ScheduleID            string    `bson:"schedule_id"`
		AttendanceDate        string    `bson:"attendance_date"`
		CapturedAt            time.Time `bson:"captured_at"`
		CandidateNIMs         []string  `bson:"candidate_nims"`
		VerificationExpiresAt time.Time `bson:"verification_expires_at"`
	}
	err = s.db.Collection("scan_events").FindOne(ctx, bson.M{"_id": "scan:" + scanID}).Decode(&event)
	if errors.Is(err, mongo.ErrNoDocuments) {
		writeError(w, http.StatusNotFound, "scan_not_found", "Sesi verifikasi tidak ditemukan.")
		return
	}
	if err != nil {
		log.Printf("load QR verification scan %s: %v", scanID, err)
		writeError(w, http.StatusInternalServerError, "database_error", "Verifikasi QR belum dapat diproses.")
		return
	}
	if event.State != "perlu_qr" {
		writeError(w, http.StatusConflict, "qr_already_used", "QR sudah digunakan atau tidak lagi aktif.")
		return
	}
	if !time.Now().Before(event.VerificationExpiresAt) || !event.VerificationExpiresAt.Equal(expiresAt) {
		writeError(w, http.StatusGone, "qr_expired", "QR kedaluwarsa. Silakan absen ulang.")
		return
	}
	if !containsString(event.CandidateNIMs, student.NIM) {
		writeError(w, http.StatusForbidden, "not_a_candidate", "Anda tidak dapat memverifikasi absensi ini.")
		return
	}
	if student.ClassID != event.ClassID {
		writeError(w, http.StatusForbidden, "not_a_candidate", "Anda bukan peserta kelas untuk scan ini.")
		return
	}

	var schedule CourseSchedule
	if err := s.db.Collection("schedules").FindOne(ctx, bson.M{
		"_id": event.ScheduleID, "class_id": event.ClassID, "device_id": event.DeviceID,
	}).Decode(&schedule); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			writeError(w, http.StatusConflict, "schedule_unavailable", "Jadwal verifikasi tidak lagi tersedia.")
			return
		}
		log.Printf("load QR verification schedule %s: %v", scanID, err)
		writeError(w, http.StatusInternalServerError, "database_error", "Verifikasi QR belum dapat diproses.")
		return
	}
	var registered struct {
		ID      string `bson:"_id"`
		NIM     string `bson:"nim"`
		Name    string `bson:"name"`
		ClassID string `bson:"class_id"`
	}
	if err := s.db.Collection("students").FindOne(ctx, bson.M{"nim": student.NIM}).Decode(&registered); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			writeError(w, http.StatusForbidden, "student_not_found", "Akun mahasiswa tidak lagi terdaftar.")
			return
		}
		log.Printf("load QR verification student %s: %v", scanID, err)
		writeError(w, http.StatusInternalServerError, "database_error", "Verifikasi QR belum dapat diproses.")
		return
	}
	if registered.ClassID != event.ClassID {
		writeError(w, http.StatusForbidden, "not_a_candidate", "Anda bukan peserta kelas untuk scan ini.")
		return
	}
	alreadyPresent, err := s.attendanceExists(ctx, registered.ID, event.ScheduleID, event.AttendanceDate)
	if err != nil {
		log.Printf("check attendance for QR scan %s: %v", scanID, err)
		writeError(w, http.StatusInternalServerError, "database_error", "Status kehadiran belum dapat diperiksa.")
		return
	}
	if alreadyPresent {
		updated, updateErr := s.db.Collection("scan_events").UpdateOne(ctx, bson.M{
			"_id": "scan:" + scanID, "state": "perlu_qr",
			"verification_expires_at": bson.M{"$gt": time.Now().UTC()},
		}, bson.M{"$set": bson.M{
			"state": "sudah_absen", "status": "Sudah absen",
			"message":       "Kehadiran untuk jadwal ini sudah tercatat.",
			"review_reason": "attendance_already_exists", "verification_used": true,
		}})
		if updateErr != nil {
			log.Printf("finish duplicate QR scan %s: %v", scanID, updateErr)
			writeError(w, http.StatusInternalServerError, "database_error", "Status kehadiran belum dapat disimpan.")
			return
		}
		if updated.MatchedCount == 0 {
			writeError(w, http.StatusConflict, "qr_already_used", "QR sudah digunakan atau kedaluwarsa.")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"result": "already", "status": "Sudah absen", "message": "Kehadiran untuk jadwal ini sudah tercatat."})
		return
	}

	status := "Hadir"
	localCapturedAt := event.CapturedAt.In(campusLocation)
	if localCapturedAt.After(scheduleStart(localCapturedAt, schedule).Add(15 * time.Minute)) {
		status = "Terlambat"
	}
	now := time.Now().UTC()
	update := bson.M{"$set": bson.M{
		"state": strings.ToLower(status), "status": status, "attendance_status": status,
		"attendance_key": attendanceKey(registered.ID, schedule.ID, event.AttendanceDate),
		"student_id":     registered.ID, "student_name": registered.Name, "nim": registered.NIM,
		"face_verified": true, "qr_verified": true, "source": "face_async_qr",
		"review_reason": "", "message": "Absensi berhasil dicatat.",
		"verification_used": true, "verification_used_at": now,
	}}
	filter := bson.M{
		"_id": "scan:" + scanID, "state": "perlu_qr",
		"candidate_nims":          registered.NIM,
		"verification_expires_at": bson.M{"$gt": now},
	}
	updated, err := s.db.Collection("scan_events").UpdateOne(ctx, filter, update)
	if mongo.IsDuplicateKeyError(err) {
		var duplicateUpdate *mongo.UpdateResult
		duplicateUpdate, err = s.db.Collection("scan_events").UpdateOne(ctx, bson.M{
			"_id": "scan:" + scanID, "state": "perlu_qr",
			"verification_expires_at": bson.M{"$gt": time.Now().UTC()},
		}, bson.M{"$set": bson.M{
			"state": "sudah_absen", "status": "Sudah absen",
			"message":       "Kehadiran untuk jadwal ini sudah tercatat.",
			"review_reason": "attendance_already_exists", "verification_used": true,
		}})
		if err == nil {
			if duplicateUpdate.MatchedCount > 0 {
				writeJSON(w, http.StatusOK, map[string]any{"result": "already", "status": "Sudah absen", "message": "Kehadiran untuk jadwal ini sudah tercatat."})
				return
			}
			writeError(w, http.StatusConflict, "qr_already_used", "QR sudah digunakan atau kedaluwarsa.")
			return
		}
	}
	if err != nil {
		log.Printf("record QR verification scan %s: %v", scanID, err)
		writeError(w, http.StatusInternalServerError, "database_error", "Absensi belum dapat dicatat.")
		return
	}
	if updated.MatchedCount == 0 {
		writeError(w, http.StatusConflict, "qr_already_used", "QR sudah digunakan atau kedaluwarsa.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"result": strings.ToLower(status), "status": status, "message": "Absensi berhasil dicatat.",
		"course": map[string]string{"code": schedule.CourseCode, "name": schedule.Name}, "room": schedule.Room,
	})
}

func containsString(values []string, expected string) bool {
	for _, value := range values {
		if value == expected {
			return true
		}
	}
	return false
}
