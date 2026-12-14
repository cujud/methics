package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // registrasi decoder untuk image.DecodeConfig
	_ "image/png"
	"log"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"dash.algorithmics/internal/store"
	"go.mongodb.org/mongo-driver/mongo"
)

// Profil akun staf (halaman /profil). Setiap staf — terutama dosen — hanya
// mengelola profilnya sendiri: nama tampilan, NIDN, email, nomor HP, foto
// profil, dan password. Role dan kelas yang diampu tetap diatur administrator.
//
// Foto profil disimpan di S3 (Garage) dengan kunci
// profiles/{user_id}/{waktu}-{acak}.{ext}; MongoDB hanya menyimpan kuncinya di
// users.photo_key. Berbeda dengan foto scan/enrollment, unggah foto profil
// WAJIB berhasil ke S3 — bila S3 mati atau tidak dikonfigurasi, unggah gagal
// dengan pesan yang jelas. Foto dilayani lewat GET /api/v1/images/{key}.

const (
	MaxProfilePhotoBytes = 2 << 20
	maxProfilePhotoSide  = 4096
	profileNameMax       = 120
)

var (
	ErrProfileName          = errors.New("nama tampilan wajib diisi (maksimal 120 karakter)")
	ErrProfileNIDN          = errors.New("NIDN harus 10 digit angka")
	ErrProfileEmail         = errors.New("format email tidak valid")
	ErrProfilePhone         = errors.New("nomor HP harus 8–15 digit, boleh diawali +")
	ErrPhotoStorageDisabled = errors.New("penyimpanan foto belum dikonfigurasi")
	ErrPhotoInvalid         = errors.New("foto harus JPEG atau PNG yang valid")
	ErrPhotoTooLarge        = errors.New("foto melebihi 2 MB")
	ErrPhotoStorage         = errors.New("penyimpanan foto tidak dapat dihubungi")
	ErrPasswordWrong        = errors.New("password lama salah")
	ErrPasswordMismatch     = errors.New("konfirmasi password tidak sama")
	ErrPasswordReuse        = errors.New("password baru sama dengan password lama")
)

var (
	nidnPattern  = regexp.MustCompile(`^[0-9]{10}$`)
	phonePattern = regexp.MustCompile(`^\+?[0-9]{8,15}$`)
)

// ProfileView adalah data profil untuk halaman.
type ProfileView struct {
	store.Profile
	PhotoURL string
	// StorageEnabled false menyembunyikan tombol unggah foto.
	StorageEnabled bool
}

// Profile memuat profil akun yang sedang login.
func (s *Server) Profile(ctx context.Context, userID string) (ProfileView, error) {
	profile, err := s.db.UserProfile(ctx, userID)
	if err != nil {
		return ProfileView{}, err
	}
	return ProfileView{Profile: profile, PhotoURL: ImageURL(profile.PhotoKey), StorageEnabled: s.images != nil}, nil
}

// NormalizeProfile merapikan dan memvalidasi isian profil.
func NormalizeProfile(input store.ProfileUpdate) (store.ProfileUpdate, error) {
	out := store.ProfileUpdate{
		DisplayName: strings.Join(strings.Fields(input.DisplayName), " "),
		NIDN:        strings.TrimSpace(input.NIDN),
		Email:       strings.ToLower(strings.TrimSpace(input.Email)),
		Phone:       strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(input.Phone)),
	}
	switch {
	case out.DisplayName == "" || utf8.RuneCountInString(out.DisplayName) > profileNameMax:
		return out, ErrProfileName
	case out.NIDN != "" && !nidnPattern.MatchString(out.NIDN):
		return out, ErrProfileNIDN
	case out.Email != "" && !validEmail(out.Email):
		return out, ErrProfileEmail
	case out.Phone != "" && !phonePattern.MatchString(out.Phone):
		return out, ErrProfilePhone
	}
	return out, nil
}

func validEmail(value string) bool {
	if len(value) > 254 {
		return false
	}
	address, err := mail.ParseAddress(value)
	return err == nil && address.Address == value && strings.Contains(value[strings.LastIndex(value, "@")+1:], ".")
}

// UpdateProfile memvalidasi lalu menyimpan profil. Isian yang sudah dirapikan
// dikembalikan agar form dapat menampilkannya kembali bila gagal.
func (s *Server) UpdateProfile(ctx context.Context, userID string, input store.ProfileUpdate) (store.ProfileUpdate, error) {
	clean, err := NormalizeProfile(input)
	if err != nil {
		return clean, err
	}
	return clean, s.db.UpdateProfile(ctx, userID, clean)
}

// validateProfilePhoto memastikan data adalah JPEG/PNG utuh dengan ukuran wajar.
func validateProfilePhoto(data []byte) (ext, contentType string, err error) {
	if len(data) == 0 {
		return "", "", ErrPhotoInvalid
	}
	if len(data) > MaxProfilePhotoBytes {
		return "", "", ErrPhotoTooLarge
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width < 1 || config.Height < 1 || config.Width > maxProfilePhotoSide || config.Height > maxProfilePhotoSide {
		return "", "", ErrPhotoInvalid
	}
	switch format {
	case "jpeg":
		return "jpg", "image/jpeg", nil
	case "png":
		return "png", "image/png", nil
	}
	return "", "", ErrPhotoInvalid
}

func profilePhotoKey(userID string, at time.Time, ext string) string {
	return "profiles/" + safeKeyPart(userID) + "/" + at.UTC().Format("20060102T150405Z") + "-" + randomSuffix() + "." + ext
}

// UploadProfilePhoto mengunggah foto baru ke S3, mencatat kuncinya, lalu
// menghapus foto lama. Bila pencatatan gagal, objek baru dihapus lagi.
func (s *Server) UploadProfilePhoto(ctx context.Context, userID string, data []byte) (string, error) {
	if s.images == nil {
		return "", ErrPhotoStorageDisabled
	}
	ext, contentType, err := validateProfilePhoto(data)
	if err != nil {
		return "", err
	}
	key := profilePhotoKey(userID, time.Now(), ext)
	putCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.images.Put(putCtx, key, contentType, data); err != nil {
		log.Printf("profile photo: upload %s gagal: %v", key, err)
		return "", ErrPhotoStorage
	}
	previous, err := s.db.SetPhotoKey(ctx, userID, key)
	if err != nil {
		s.deleteImage(ctx, key)
		return "", err
	}
	if previous != "" && previous != key {
		s.deleteImage(ctx, previous)
	}
	return key, nil
}

// DeleteProfilePhoto menghapus kunci foto dari akun lalu objeknya dari S3.
// Mengembalikan false bila akun memang belum punya foto.
func (s *Server) DeleteProfilePhoto(ctx context.Context, userID string) (bool, error) {
	previous, err := s.db.SetPhotoKey(ctx, userID, "")
	if err != nil {
		return false, err
	}
	if previous == "" {
		return false, nil
	}
	s.deleteImage(ctx, previous)
	return true, nil
}

// ChangePassword mengganti password akun sendiri.
func (s *Server) ChangePassword(ctx context.Context, userID, current, next, confirm string) error {
	switch {
	case current == "" || next == "":
		return ErrMissingFields
	case len(next) < store.MinPasswordLength:
		return ErrPasswordTooShort
	case next != confirm:
		return ErrPasswordMismatch
	case next == current:
		return ErrPasswordReuse
	}
	err := s.db.ChangePassword(ctx, userID, current, next)
	if errors.Is(err, store.ErrWrongPassword) {
		return ErrPasswordWrong
	}
	return err
}

// ProfileErrorMessage memetakan error profil ke pesan UI.
func ProfileErrorMessage(err error) string {
	switch {
	case errors.Is(err, ErrProfileName):
		return "Nama wajib diisi dan maksimal 120 karakter."
	case errors.Is(err, ErrProfileNIDN):
		return "NIDN harus berisi 10 angka."
	case errors.Is(err, ErrProfileEmail):
		return "Masukkan alamat email yang valid."
	case errors.Is(err, ErrProfilePhone):
		return "Nomor HP harus berisi 8–15 angka. Tanda + boleh ditambahkan di awal."
	case errors.Is(err, ErrPhotoInvalid):
		return "Pilih foto JPG atau PNG yang dapat dibuka."
	case errors.Is(err, ErrPasswordWrong):
		return "Kata sandi lama tidak sesuai."
	case errors.Is(err, ErrPasswordMismatch):
		return "Kata sandi baru dan ulangannya tidak sama."
	case errors.Is(err, ErrPasswordReuse):
		return "Kata sandi baru harus berbeda dari kata sandi lama."
	case errors.Is(err, ErrPhotoTooLarge):
		return "Ukuran foto melebihi 2 MB. Pilih foto yang lebih kecil."
	case errors.Is(err, ErrPhotoStorageDisabled):
		return "Fitur unggah foto belum tersedia. Silakan hubungi administrator."
	case errors.Is(err, ErrPhotoStorage):
		return "Foto belum tersimpan. Periksa koneksi lalu coba lagi."
	case errors.Is(err, ErrPasswordTooShort):
		return fmt.Sprintf("Kata sandi baru harus berisi minimal %d karakter.", store.MinPasswordLength)
	case errors.Is(err, ErrMissingFields):
		return "Isi kata sandi lama dan kata sandi baru."
	case errors.Is(err, mongo.ErrNoDocuments):
		return "Akun tidak ditemukan atau sudah dinonaktifkan."
	}
	return "Perubahan belum dapat disimpan. Coba lagi."
}
