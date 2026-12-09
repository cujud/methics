package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
)

func testFaceServer(t *testing.T, handler http.HandlerFunc) (*Server, func()) {
	t.Helper()
	httpServer := httptest.NewServer(handler)
	server := New(nil, Config{
		FaceServiceURL:   httpServer.URL,
		FaceServiceToken: "test-token",
	})
	server.client = httpServer.Client()
	return server, httpServer.Close
}

func TestRegisterFaceImagesUsesMethicsFaceContract(t *testing.T) {
	server, closeServer := testFaceServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/register-image" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatalf("missing service authorization")
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatalf("parse multipart request: %v", err)
		}
		if got := r.FormValue("nim"); got != "241011001" {
			t.Fatalf("nim = %q", got)
		}
		if got := r.FormValue("confirm_twin_of"); got != "241011002" {
			t.Fatalf("confirm_twin_of = %q", got)
		}
		files := r.MultipartForm.File["images"]
		if len(files) != 2 {
			t.Fatalf("received %d images, want 2", len(files))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"registered","nim":"241011001","num_embeddings":8}`))
	})
	defer closeServer()

	_, err := server.registerFaceImages(context.Background(), "241011001", "241011002", []EnrollImage{
		{Data: []byte("first"), Filename: "first.jpg"},
		{Data: []byte("second"), Filename: "second.jpg"},
	})
	if err != nil {
		t.Fatalf("registerFaceImages returned error: %v", err)
	}
}

func TestRegisterFaceVideoUsesMethicsFaceContract(t *testing.T) {
	server, closeServer := testFaceServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/register" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatalf("missing service authorization")
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatalf("parse multipart request: %v", err)
		}
		if r.FormValue("nim") != "241011001" || r.FormValue("confirm_twin_of") != "241011002" {
			t.Fatalf("unexpected enrollment fields: nim=%q confirm_twin_of=%q", r.FormValue("nim"), r.FormValue("confirm_twin_of"))
		}
		videos := r.MultipartForm.File["video"]
		if len(videos) != 1 || videos[0].Filename != "enrollment.webm" {
			t.Fatalf("unexpected video files: %#v", videos)
		}
		file, err := videos[0].Open()
		if err != nil {
			t.Fatalf("open uploaded video: %v", err)
		}
		defer file.Close()
		var content bytes.Buffer
		if _, err := content.ReadFrom(file); err != nil || content.String() != "video-data" {
			t.Fatalf("uploaded video content = %q, err=%v", content.String(), err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"registered","nim":"241011001","num_embeddings":8,"video":{"frames_used":8}}`))
	})
	defer closeServer()

	_, err := server.registerFaceVideo(context.Background(), "241011001", "241011002", EnrollVideo{
		Data:     []byte("video-data"),
		Filename: "enrollment.webm",
	})
	if err != nil {
		t.Fatalf("registerFaceVideo returned error: %v", err)
	}
}

func TestRegisterFaceVideoRejectsOversizedVideo(t *testing.T) {
	server, closeServer := testFaceServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	defer closeServer()

	_, err := server.registerFaceVideo(context.Background(), "241011001", "", EnrollVideo{
		Data:     make([]byte, MaxEnrollVideoBytes+1),
		Filename: "enrollment.webm",
	})
	if !errors.Is(err, ErrVideoTooLarge) {
		t.Fatalf("error = %v, want ErrVideoTooLarge", err)
	}
}

func TestReadEnrollVideoUsesVideoField(t *testing.T) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	video, err := writer.CreateFormFile("video", "capture.webm")
	if err != nil {
		t.Fatalf("create video form field: %v", err)
	}
	if _, err := video.Write([]byte("video-data")); err != nil {
		t.Fatalf("write video form field: %v", err)
	}
	preview, err := writer.CreateFormFile("preview", "preview.jpg")
	if err != nil {
		t.Fatalf("create preview form field: %v", err)
	}
	if _, err := preview.Write([]byte{0xff, 0xd8, 0xff, 0x00}); err != nil {
		t.Fatalf("write preview form field: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, "/partials/mahasiswa/241011001/face-template", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	videoData, err := ReadEnrollVideo(httptest.NewRecorder(), request)
	if err != nil {
		t.Fatalf("ReadEnrollVideo returned error: %v", err)
	}
	if string(videoData.Data) != "video-data" || videoData.Filename != "enrollment.webm" || len(videoData.Preview) == 0 {
		t.Fatalf("unexpected video payload: filename=%q data=%q", videoData.Filename, videoData.Data)
	}
}

func TestMatchFramesUsesIdentifyNIM(t *testing.T) {
	server, closeServer := testFaceServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/identify" {
			t.Fatalf("path = %q, want /identify", r.URL.Path)
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatalf("parse multipart request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(identifyResponse{
			Status:     "match",
			NIM:        stringPointer("241011001"),
			Similarity: floatPointer(0.91),
			Confidence: 0.99,
		})
	})
	defer closeServer()

	results, err := server.matchFrames(context.Background(), [][]byte{[]byte("frame")}, 1)
	if err != nil {
		t.Fatalf("matchFrames returned error: %v", err)
	}
	verdict := decideFrames(results, 1)
	if verdict.StudentNIM != "241011001" || verdict.FramesMatched != 1 {
		t.Fatalf("unexpected verdict: %+v", verdict)
	}
}

func TestAmbiguousFaceNeverBecomesAttendanceMatch(t *testing.T) {
	results := []frameMatch{{
		HasFace:    true,
		Status:     "twin",
		StudentNIM: "241011001",
		Score:      0.93,
	}}
	verdict := decideFrames(results, 1)
	status, result, _ := scanStatus(verdict, true, false, 1)
	if verdict.StudentNIM != "" || !verdict.NeedsReview || status != "Perlu ditinjau" || result != ScanResultReview {
		t.Fatalf("ambiguous face was not safely rejected: verdict=%+v status=%q result=%q", verdict, status, result)
	}
}

func TestMissingFaceSubjectIsNotEnrolled(t *testing.T) {
	server, closeServer := testFaceServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/subjects/241011001" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		http.Error(w, `{"detail":"Subject not found"}`, http.StatusNotFound)
	})
	defer closeServer()

	_, enrolled, err := server.faceSubject(context.Background(), "241011001")
	if err != nil || enrolled {
		t.Fatalf("faceSubject returned enrolled=%t, err=%v; want false, nil", enrolled, err)
	}
}

func TestDeleteFaceSubjectUsesMethicsFaceContract(t *testing.T) {
	server, closeServer := testFaceServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Path != "/subjects/241011001" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatal("missing service authorization")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"nim":"241011001","deleted":true}`))
	})
	defer closeServer()

	if err := server.deleteFaceSubject(context.Background(), "241011001"); err != nil {
		t.Fatalf("deleteFaceSubject returned error: %v", err)
	}
}

func TestDeleteMissingFaceSubjectIsIdempotent(t *testing.T) {
	server, closeServer := testFaceServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Path != "/subjects/241011001" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		http.Error(w, `{"detail":"Subject not found"}`, http.StatusNotFound)
	})
	defer closeServer()

	if err := server.deleteFaceSubject(context.Background(), "241011001"); err != nil {
		t.Fatalf("deleteFaceSubject returned error for missing face subject: %v", err)
	}
}

func TestLegacyInvalidNIMDoesNotCallFaceService(t *testing.T) {
	called := false
	server, closeServer := testFaceServer(t, func(w http.ResponseWriter, r *http.Request) {
		called = true
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	})
	defer closeServer()

	statuses, err := server.faceEnrollmentStatuses(context.Background(), []string{"IK24/001"})
	if err != nil || len(statuses) != 0 || called {
		t.Fatalf("statuses=%v err=%v serviceCalled=%t; want empty, nil, false", statuses, err, called)
	}
}

func TestPossibleDuplicateReturnsConflict(t *testing.T) {
	server, closeServer := testFaceServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"status":"possible_duplicate",
			"nim":"241011001",
			"similar_subjects":[{"nim":"241011009","similarity":0.84}]
		}`))
	})
	defer closeServer()

	detail, err := server.registerStudentFace(context.Background(), "241011001", "", []EnrollImage{{Data: []byte("image")}})
	if !errors.Is(err, ErrFaceAlreadyEnrolled) {
		t.Fatalf("error = %v, want ErrFaceAlreadyEnrolled", err)
	}
	if detail["conflictNim"] != "241011009" {
		t.Fatalf("conflictNim = %#v", detail["conflictNim"])
	}
}

func stringPointer(value string) *string { return &value }

func floatPointer(value float64) *float64 { return &value }
