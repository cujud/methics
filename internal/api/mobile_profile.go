package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"dash.algorithmics/internal/security"
	"dash.algorithmics/internal/storage"
)

const mobileProfilePhotoField = "photo"

func mobileProfilePhotoKey(studentID string, at time.Time, ext string) string {
	return "student-profiles/" + safeKeyPart(studentID) + "/" +
		at.UTC().Format("20060102T150405Z") + "-" + randomSuffix() + "." + ext
}

func (s *Server) mobileProfilePhoto(w http.ResponseWriter, r *http.Request) {
	student, ok := security.MobilePrincipalFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Autentikasi mahasiswa diperlukan.")
		return
	}
	if s.images == nil {
		writeError(w, http.StatusServiceUnavailable, "image_storage_disabled", "Penyimpanan foto belum dikonfigurasi.")
		return
	}
	key, err := s.db.StudentProfilePhotoKey(r.Context(), student.StudentID)
	if err != nil {
		log.Printf("read mobile profile photo key for %s: %v", student.StudentID, err)
		writeError(w, http.StatusInternalServerError, "database_error", "Foto profil tidak dapat dimuat.")
		return
	}
	if key == "" {
		writeError(w, http.StatusNotFound, "photo_not_found", "Foto profil belum diunggah.")
		return
	}
	body, contentType, size, err := s.images.Get(r.Context(), key)
	if errors.Is(err, storage.ErrNotFound) {
		writeError(w, http.StatusNotFound, "photo_not_found", "Foto profil tidak ditemukan di penyimpanan.")
		return
	}
	if err != nil {
		log.Printf("read mobile profile photo %s: %v", key, err)
		writeError(w, http.StatusBadGateway, "image_storage_error", "Penyimpanan foto tidak dapat dihubungi.")
		return
	}
	defer body.Close()
	if contentType != "image/jpeg" && contentType != "image/png" {
		contentType = "image/jpeg"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if size > 0 {
		w.Header().Set("Content-Length", fmt.Sprint(size))
	}
	if _, err := io.Copy(w, body); err != nil {
		log.Printf("stream mobile profile photo %s: %v", key, err)
	}
}

func (s *Server) uploadMobileProfilePhoto(w http.ResponseWriter, r *http.Request) {
	student, ok := security.MobilePrincipalFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Autentikasi mahasiswa diperlukan.")
		return
	}
	if s.images == nil {
		writeError(w, http.StatusServiceUnavailable, "image_storage_disabled", "Penyimpanan foto belum dikonfigurasi.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, MaxProfilePhotoBytes+(64<<10))
	if err := r.ParseMultipartForm(MaxProfilePhotoBytes); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "photo_too_large", "Ukuran foto maksimal 2 MB.")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_photo", "Kirim satu foto JPEG atau PNG dengan ukuran maksimal 2 MB.")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	files := r.MultipartForm.File[mobileProfilePhotoField]
	if len(files) != 1 {
		writeError(w, http.StatusBadRequest, "invalid_photo", "Pilih tepat satu foto profil.")
		return
	}
	file, err := files[0].Open()
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_photo", "Foto profil tidak dapat dibaca.")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, MaxProfilePhotoBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_photo", "Foto profil tidak dapat dibaca.")
		return
	}
	ext, contentType, err := validateProfilePhoto(data)
	if err != nil {
		status := http.StatusBadRequest
		code := "invalid_photo"
		if errors.Is(err, ErrPhotoTooLarge) {
			status = http.StatusRequestEntityTooLarge
			code = "photo_too_large"
		}
		writeError(w, status, code, ProfileErrorMessage(err))
		return
	}

	key := mobileProfilePhotoKey(student.StudentID, time.Now(), ext)
	ctx, cancel := contextWithImageTimeout(r)
	defer cancel()
	if err := s.images.Put(ctx, key, contentType, data); err != nil {
		log.Printf("upload mobile profile photo %s: %v", key, err)
		writeError(w, http.StatusBadGateway, "image_storage_error", "Foto profil gagal disimpan ke storage.")
		return
	}
	previous, err := s.db.SetStudentProfilePhotoKey(r.Context(), student.StudentID, key)
	if err != nil {
		s.deleteImage(r.Context(), key)
		log.Printf("save mobile profile photo key for %s: %v", student.StudentID, err)
		writeError(w, http.StatusInternalServerError, "database_error", "Foto tersimpan sementara, tetapi profil gagal diperbarui.")
		return
	}
	previousPhotoRemoved := true
	if previous != "" && previous != key {
		cleanupCtx, cleanupCancel := contextWithImageTimeout(r)
		if err := s.images.Delete(cleanupCtx, previous); err != nil {
			previousPhotoRemoved = false
			log.Printf("delete replaced mobile profile photo %s: %v", previous, err)
		}
		cleanupCancel()
	}
	writeJSON(w, http.StatusOK, map[string]bool{
		"photoUpdated": true, "previousPhotoRemoved": previousPhotoRemoved,
	})
}

func (s *Server) deleteMobileProfilePhoto(w http.ResponseWriter, r *http.Request) {
	student, ok := security.MobilePrincipalFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Autentikasi mahasiswa diperlukan.")
		return
	}
	key, err := s.db.SetStudentProfilePhotoKey(r.Context(), student.StudentID, "")
	if err != nil {
		log.Printf("remove mobile profile photo key for %s: %v", student.StudentID, err)
		writeError(w, http.StatusInternalServerError, "database_error", "Foto profil tidak dapat dihapus.")
		return
	}
	if key == "" {
		writeError(w, http.StatusNotFound, "photo_not_found", "Foto profil belum diunggah.")
		return
	}
	storageCleaned := s.images != nil
	if s.images != nil {
		ctx, cancel := contextWithImageTimeout(r)
		if err := s.images.Delete(ctx, key); err != nil {
			storageCleaned = false
			log.Printf("delete mobile profile photo %s: %v", key, err)
		}
		cancel()
	}
	writeJSON(w, http.StatusOK, map[string]bool{
		"photoDeleted": true, "storageCleaned": storageCleaned,
	})
}

func contextWithImageTimeout(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
}
