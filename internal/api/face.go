package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

const (
	MaxEnrollPhotos             = 6
	maxFaceServiceResponseBytes = 2 << 20
	identifyFaceTimeout         = 10 * time.Second
	registerFaceTimeout         = 30 * time.Second
	registerVideoTimeout        = 60 * time.Second
)

var (
	ErrNoFace                 = errors.New("no face detected")
	ErrInvalidImage           = errors.New("image cannot be decoded")
	ErrFaceAlreadyEnrolled    = errors.New("face is similar to another student")
	ErrInconsistentFaces      = errors.New("enrollment images are inconsistent")
	ErrTooManyPhotos          = errors.New("too many enrollment photos")
	ErrFaceRegistrationFailed = errors.New("face registration failed")
	ErrMultipleFaces          = errors.New("multiple faces detected")
	ErrInvalidTwinConfirm     = errors.New("invalid twin confirmation")
	ErrInvalidVideo           = errors.New("invalid enrollment video")
	ErrVideoTooLarge          = errors.New("enrollment video too large")
)

type PhotoError struct {
	Photo int
	Err   error
}

func (e *PhotoError) Error() string { return fmt.Sprintf("photo %d: %v", e.Photo, e.Err) }
func (e *PhotoError) Unwrap() error { return e.Err }

func PhotoNumber(err error) int {
	var photoErr *PhotoError
	if errors.As(err, &photoErr) {
		return photoErr.Photo
	}
	return 0
}

type EnrollImage struct {
	Data     []byte
	Filename string
}

type EnrollVideo struct {
	Data     []byte
	Filename string
	Preview  []byte
}

type faceServiceError struct {
	Status int
	Detail string
}

func (e *faceServiceError) Error() string {
	return fmt.Sprintf("face service returned %d: %s", e.Status, e.Detail)
}

type faceCandidate struct {
	NIM        string   `json:"nim"`
	Similarity *float64 `json:"similarity"`
}

type identifyResponse struct {
	Status                     string          `json:"status"`
	NIM                        *string         `json:"nim"`
	Similarity                 *float64        `json:"similarity"`
	Candidates                 []faceCandidate `json:"candidates"`
	NeedsSecondaryVerification bool            `json:"needs_secondary_verification"`
	Confidence                 float64         `json:"confidence"`
	ProcessingTimeMS           float64         `json:"processing_time_ms"`
}

type faceRegistrationResponse struct {
	Status          string          `json:"status"`
	NIM             string          `json:"nim"`
	Reason          string          `json:"reason"`
	Detail          string          `json:"detail"`
	NumEmbeddings   int             `json:"num_embeddings"`
	SimilarSubjects []faceCandidate `json:"similar_subjects"`
	ImageIssues     []struct {
		Index    int    `json:"index"`
		Filename string `json:"filename"`
		Reason   string `json:"reason"`
		Detail   string `json:"detail"`
	} `json:"image_issues"`
	ProcessingTimeMS float64 `json:"processing_time_ms"`
}

type FaceSubject struct {
	NIM                    string         `json:"nim"`
	Embeddings             map[string]int `json:"embeddings"`
	ActiveModelID          string         `json:"active_model_id"`
	EnrolledForActiveModel bool           `json:"enrolled_for_active_model"`
}

func (s *Server) postFaceFiles(ctx context.Context, path string, fields map[string]string, field string, files []EnrollImage, timeout time.Duration, out any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for name, value := range fields {
		if err := writer.WriteField(name, value); err != nil {
			return fmt.Errorf("write face service field %q: %w", name, err)
		}
	}
	for _, file := range files {
		part, err := writer.CreateFormFile(field, file.Filename)
		if err != nil {
			return fmt.Errorf("create face service upload: %w", err)
		}
		if _, err := part.Write(file.Data); err != nil {
			return fmt.Errorf("write face service upload: %w", err)
		}
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("finish face service upload: %w", err)
	}

	return s.requestFaceService(ctx, http.MethodPost, path, &body, writer.FormDataContentType(), out)
}

func (s *Server) requestFaceService(ctx context.Context, method, path string, body io.Reader, contentType string, out any) error {
	endpoint := strings.TrimRight(s.config.FaceServiceURL, "/") + path
	request, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return fmt.Errorf("create face service request: %w", err)
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	if s.config.FaceServiceToken != "" {
		request.Header.Set("Authorization", "Bearer "+s.config.FaceServiceToken)
	}

	response, err := s.client.Do(request)
	if err != nil {
		return fmt.Errorf("call face service: %w", err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxFaceServiceResponseBytes+1))
	if err != nil {
		return fmt.Errorf("read face service response: %w", err)
	}
	if len(raw) > maxFaceServiceResponseBytes {
		return fmt.Errorf("face service response exceeds %d bytes", maxFaceServiceResponseBytes)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return &faceServiceError{Status: response.StatusCode, Detail: errorDetail(raw)}
	}
	if len(raw) == 0 {
		return errors.New("face service returned an empty response")
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("decode face service response: %w", err)
	}
	return nil
}

func errorDetail(raw []byte) string {
	var payload struct {
		Detail any `json:"detail"`
	}
	if json.Unmarshal(raw, &payload) == nil {
		if text, ok := payload.Detail.(string); ok {
			return text
		}
	}
	return strings.TrimSpace(string(raw))
}

func (s *Server) identifyFace(ctx context.Context, image []byte, filename string) (identifyResponse, error) {
	if filename == "" {
		filename = "capture.jpg"
	}
	var result identifyResponse
	err := s.postFaceFiles(ctx, "/identify", nil, "image", []EnrollImage{{Data: image, Filename: filename}}, identifyFaceTimeout, &result)
	if err != nil {
		var serviceErr *faceServiceError
		if errors.As(err, &serviceErr) {
			switch {
			case serviceErr.Status == http.StatusBadRequest:
				return identifyResponse{}, ErrInvalidImage
			case serviceErr.Status == http.StatusUnprocessableEntity && strings.Contains(strings.ToLower(serviceErr.Detail), "no face"):
				return identifyResponse{}, ErrNoFace
			case serviceErr.Status == http.StatusUnprocessableEntity && strings.Contains(strings.ToLower(serviceErr.Detail), "multiple faces"):
				return identifyResponse{}, ErrMultipleFaces
			}
		}
		return identifyResponse{}, fmt.Errorf("%w: %v", ErrFaceService, err)
	}
	if result.Status != "match" && result.Status != "twin" && result.Status != "ambiguous" && result.Status != "no_match" {
		return identifyResponse{}, fmt.Errorf("%w: invalid /identify status %q", ErrFaceService, result.Status)
	}
	if result.Confidence < 0 || result.Confidence > 1 {
		return identifyResponse{}, fmt.Errorf("%w: invalid /identify confidence", ErrFaceService)
	}
	if result.Similarity != nil && (*result.Similarity < 0 || *result.Similarity > 1) {
		return identifyResponse{}, fmt.Errorf("%w: invalid /identify similarity", ErrFaceService)
	}
	if result.Status == "match" && (result.NIM == nil || !ValidNIM(*result.NIM)) {
		return identifyResponse{}, fmt.Errorf("%w: /identify match response has no valid NIM", ErrFaceService)
	}
	if result.Status == "twin" && (result.NIM == nil || !ValidNIM(*result.NIM)) {
		return identifyResponse{}, fmt.Errorf("%w: /identify twin response has no valid NIM", ErrFaceService)
	}
	for _, candidate := range result.Candidates {
		if !ValidNIM(candidate.NIM) {
			return identifyResponse{}, fmt.Errorf("%w: /identify returned an invalid candidate NIM", ErrFaceService)
		}
	}
	if result.NIM != nil {
		nim := normalizeNIM(*result.NIM)
		result.NIM = &nim
	}
	for i := range result.Candidates {
		result.Candidates[i].NIM = normalizeNIM(result.Candidates[i].NIM)
	}
	return result, nil
}

func (s *Server) registerFaceImages(ctx context.Context, nim, confirmTwinOf string, images []EnrollImage) (faceRegistrationResponse, error) {
	if len(images) == 0 {
		return faceRegistrationResponse{}, ErrInvalidImage
	}
	if len(images) > MaxEnrollPhotos {
		return faceRegistrationResponse{}, ErrTooManyPhotos
	}
	files := make([]EnrollImage, len(images))
	for i, image := range images {
		ext, _ := imageExtension(image.Data)
		files[i] = EnrollImage{Data: image.Data, Filename: fmt.Sprintf("foto-%d.%s", i+1, ext)}
	}

	fields := map[string]string{"nim": nim}
	if confirmTwinOf != "" {
		fields["confirm_twin_of"] = confirmTwinOf
	}
	var result faceRegistrationResponse
	err := s.postFaceFiles(ctx, "/register-image", fields, "images", files, registerFaceTimeout, &result)
	return validateFaceRegistrationResponse(nim, result, err, ErrInvalidImage, nil)
}

func (s *Server) registerFaceVideo(ctx context.Context, nim, confirmTwinOf string, video EnrollVideo) (faceRegistrationResponse, error) {
	if len(video.Data) == 0 {
		return faceRegistrationResponse{}, ErrInvalidVideo
	}
	if len(video.Data) > MaxEnrollVideoBytes {
		return faceRegistrationResponse{}, ErrVideoTooLarge
	}
	filename := video.Filename
	if filename == "" {
		filename = "enrollment.webm"
	}
	filename = strings.ToLower(filename)
	if !strings.HasSuffix(filename, ".webm") && !strings.HasSuffix(filename, ".mp4") &&
		!strings.HasSuffix(filename, ".mov") && !strings.HasSuffix(filename, ".avi") {
		return faceRegistrationResponse{}, ErrInvalidVideo
	}
	fields := map[string]string{"nim": nim}
	if confirmTwinOf != "" {
		fields["confirm_twin_of"] = confirmTwinOf
	}
	var result faceRegistrationResponse
	err := s.postFaceFiles(ctx, "/register", fields, "video", []EnrollImage{{Data: video.Data, Filename: filename}}, registerVideoTimeout, &result)
	return validateFaceRegistrationResponse(nim, result, err, ErrInvalidVideo, ErrVideoTooLarge)
}

func validateFaceRegistrationResponse(nim string, result faceRegistrationResponse, err error, invalidInputErr, tooLargeErr error) (faceRegistrationResponse, error) {
	if err != nil {
		var serviceErr *faceServiceError
		if errors.As(err, &serviceErr) {
			switch serviceErr.Status {
			case http.StatusBadRequest:
				return faceRegistrationResponse{}, invalidInputErr
			case http.StatusRequestEntityTooLarge:
				if tooLargeErr != nil {
					return faceRegistrationResponse{}, tooLargeErr
				}
			}
		}
		return faceRegistrationResponse{}, fmt.Errorf("%w: %v", ErrFaceService, err)
	}
	if result.NIM != nim {
		return faceRegistrationResponse{}, fmt.Errorf("%w: registration returned a different NIM", ErrFaceService)
	}
	switch result.Status {
	case "registered":
		if result.NumEmbeddings <= 0 {
			return faceRegistrationResponse{}, fmt.Errorf("%w: registration returned no embeddings", ErrFaceService)
		}
	case "possible_duplicate":
		return result, ErrFaceAlreadyEnrolled
	case "failed":
		err := ErrFaceRegistrationFailed
		switch result.Reason {
		case "no_face":
			err = ErrNoFace
		case "ambiguous_face", "inconsistent_identity":
			err = ErrInconsistentFaces
		}
		if len(result.ImageIssues) > 0 && result.ImageIssues[0].Index > 0 {
			return result, &PhotoError{Photo: result.ImageIssues[0].Index, Err: err}
		}
		return result, err
	default:
		return faceRegistrationResponse{}, fmt.Errorf("%w: invalid registration status %q", ErrFaceService, result.Status)
	}
	return result, nil
}

func (s *Server) faceSubject(ctx context.Context, nim string) (FaceSubject, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var subject FaceSubject
	err := s.requestFaceService(ctx, http.MethodGet, "/subjects/"+url.PathEscape(nim), nil, "", &subject)
	if err != nil {
		var serviceErr *faceServiceError
		if errors.As(err, &serviceErr) && serviceErr.Status == http.StatusNotFound {
			return FaceSubject{}, false, nil
		}
		return FaceSubject{}, false, fmt.Errorf("%w: %v", ErrFaceService, err)
	}
	if subject.NIM != nim {
		return FaceSubject{}, false, fmt.Errorf("%w: /subjects returned a different NIM", ErrFaceService)
	}
	return subject, subject.EnrolledForActiveModel, nil
}

func (s *Server) deleteFaceSubject(ctx context.Context, nim string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var result struct {
		NIM     string `json:"nim"`
		Deleted bool   `json:"deleted"`
	}
	err := s.requestFaceService(ctx, http.MethodDelete, "/subjects/"+url.PathEscape(nim), nil, "", &result)
	if err != nil {
		var serviceErr *faceServiceError
		if errors.As(err, &serviceErr) && serviceErr.Status == http.StatusNotFound {
			return nil
		}
		return fmt.Errorf("%w: %v", ErrFaceService, err)
	}
	if result.NIM != nim || !result.Deleted {
		return fmt.Errorf("%w: invalid /subjects delete response", ErrFaceService)
	}
	return nil
}

// DeleteFaceEnrollment removes face embeddings and enrollment audit photos
// while retaining the student, mobile account, and attendance history.
func (s *Server) DeleteFaceEnrollment(ctx context.Context, nim string) error {
	nim = strings.ToUpper(strings.TrimSpace(nim))
	if !ValidNIM(nim) {
		return ErrInvalidNIM
	}

	var student struct {
		ID string `bson:"_id"`
	}
	if err := s.db.Collection("students").FindOne(ctx, bson.M{"nim": nim}).Decode(&student); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return ErrStudentNotFound
		}
		return err
	}
	if err := s.deleteFaceSubject(ctx, nim); err != nil {
		return err
	}

	var enrollment struct {
		ImageKey  string   `bson:"image_key"`
		ImageKeys []string `bson:"image_keys"`
	}
	err := s.db.Collection("face_images").FindOne(ctx, bson.M{"student_id": student.ID}).Decode(&enrollment)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		return err
	}
	if err == nil {
		for _, key := range enrollmentKeys(enrollment.ImageKey, enrollment.ImageKeys) {
			s.deleteImage(ctx, key)
		}
		if _, err := s.db.Collection("face_images").DeleteOne(ctx, bson.M{"student_id": student.ID}); err != nil {
			return err
		}
	}
	return nil
}

func faceSubjectTemplateCount(subject FaceSubject) int {
	if subject.ActiveModelID == "" {
		return 0
	}
	return subject.Embeddings[subject.ActiveModelID]
}

func (s *Server) registerStudentFace(ctx context.Context, nim, confirmTwinOf string, images []EnrollImage) (map[string]any, error) {
	registration, err := s.registerFaceImages(ctx, nim, confirmTwinOf, images)
	return faceRegistrationDetail(registration, err)
}

func (s *Server) registerStudentFaceVideo(ctx context.Context, nim, confirmTwinOf string, video EnrollVideo) (map[string]any, error) {
	registration, err := s.registerFaceVideo(ctx, nim, confirmTwinOf, video)
	return faceRegistrationDetail(registration, err)
}

func faceRegistrationDetail(registration faceRegistrationResponse, err error) (map[string]any, error) {
	detail := map[string]any{
		"status":           registration.Status,
		"reason":           registration.Reason,
		"detail":           registration.Detail,
		"numEmbeddings":    registration.NumEmbeddings,
		"similarSubjects":  registration.SimilarSubjects,
		"imageIssues":      registration.ImageIssues,
		"processingTimeMs": registration.ProcessingTimeMS,
	}
	if errors.Is(err, ErrFaceAlreadyEnrolled) && len(registration.SimilarSubjects) > 0 {
		detail["conflictNim"] = registration.SimilarSubjects[0].NIM
	}
	return detail, err
}

func (s *Server) faceEnrollmentStatuses(ctx context.Context, nims []string) (map[string]FaceSubject, error) {
	statuses := make(map[string]FaceSubject, len(nims))
	if len(nims) == 0 {
		return statuses, nil
	}
	type result struct {
		nim      string
		subject  FaceSubject
		enrolled bool
		err      error
	}
	jobs := make(chan string)
	validNIMs := make([]string, 0, len(nims))
	for _, nim := range nims {
		if !ValidNIM(nim) {
			log.Printf("face service status skipped invalid stored NIM %q", nim)
			continue
		}
		validNIMs = append(validNIMs, nim)
	}
	if len(validNIMs) == 0 {
		return statuses, nil
	}
	results := make(chan result, len(validNIMs))
	var workers sync.WaitGroup
	workerCount := min(8, len(validNIMs))
	for i := 0; i < workerCount; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for nim := range jobs {
				subject, enrolled, err := s.faceSubject(ctx, nim)
				results <- result{nim: nim, subject: subject, enrolled: enrolled, err: err}
			}
		}()
	}
	go func() {
		for _, nim := range validNIMs {
			jobs <- nim
		}
		close(jobs)
		workers.Wait()
		close(results)
	}()
	for item := range results {
		if item.err != nil {
			return nil, item.err
		}
		if item.enrolled {
			statuses[item.nim] = item.subject
		}
	}
	return statuses, nil
}
