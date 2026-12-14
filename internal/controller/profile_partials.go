package controller

import (
	"errors"
	"io"
	"log"
	"net/http"
	"strings"

	"dash.algorithmics/internal/api"
	"dash.algorithmics/internal/security"
	"dash.algorithmics/internal/store"
)

// Fragment profil akun sendiri (/profil). Semua staf (dosen dan
// administrator) hanya bisa mengubah akunnya sendiri: user ID selalu diambil
// dari Principal sesi, tidak pernah dari input.

type profileMessage struct {
	Notice string
	Error  string
}

type profileFragmentData struct {
	Profile     api.ProfileView
	Classes     string
	MinPassword int
	Form        store.ProfileUpdate
	Photo       profileMessage
	Details     profileMessage
	Password    profileMessage
}

// renderProfile memuat profil terbaru lalu merender fragment. form != nil
// mempertahankan isian (mis. setelah validasi gagal).
func (p *Partials) renderProfile(w http.ResponseWriter, r *http.Request, principal security.Principal, form *store.ProfileUpdate, mutate func(*profileFragmentData)) {
	profile, err := p.server.Profile(r.Context(), principal.UserID)
	if err != nil {
		http.Error(w, "Gagal memuat profil.", http.StatusInternalServerError)
		return
	}
	data := profileFragmentData{Profile: profile, MinPassword: store.MinPasswordLength}
	switch {
	case profile.Role == "administrator":
		data.Classes = "Semua kelas"
	case len(profile.ClassIDs) == 0:
		data.Classes = "Belum ada kelas"
	default:
		data.Classes = strings.Join(profile.ClassIDs, ", ")
	}
	data.Form = store.ProfileUpdate{DisplayName: profile.DisplayName, NIDN: profile.NIDN, Email: profile.Email, Phone: profile.Phone}
	if form != nil {
		data.Form = *form
	}
	if mutate != nil {
		mutate(&data)
	}
	p.render(w, "profil_fragment", data)
}

// profile: GET /partials/profil
func (p *Partials) profile(w http.ResponseWriter, r *http.Request) {
	principal, ok := principalOrError(w, r)
	if !ok {
		return
	}
	p.renderProfile(w, r, principal, nil, nil)
}

// updateProfile: POST /partials/profil
func (p *Partials) updateProfile(w http.ResponseWriter, r *http.Request) {
	principal, ok := principalOrError(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Formulir tidak valid.", http.StatusBadRequest)
		return
	}
	input := store.ProfileUpdate{
		DisplayName: r.PostFormValue("displayName"),
		NIDN:        r.PostFormValue("nidn"),
		Email:       r.PostFormValue("email"),
		Phone:       r.PostFormValue("phone"),
	}
	clean, err := p.server.UpdateProfile(r.Context(), principal.UserID, input)
	if err != nil {
		if !isProfileValidation(err) {
			log.Printf("profil %s: simpan gagal: %v", principal.UserID, err)
		}
		p.renderProfile(w, r, principal, &clean, func(d *profileFragmentData) { d.Details.Error = api.ProfileErrorMessage(err) })
		return
	}
	p.renderProfile(w, r, principal, nil, func(d *profileFragmentData) { d.Details.Notice = "Profil tersimpan." })
}

// changePassword: POST /partials/profil/password
func (p *Partials) changePassword(w http.ResponseWriter, r *http.Request) {
	principal, ok := principalOrError(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Formulir tidak valid.", http.StatusBadRequest)
		return
	}
	err := p.server.ChangePassword(r.Context(), principal.UserID,
		r.PostFormValue("currentPassword"), r.PostFormValue("newPassword"), r.PostFormValue("confirmPassword"))
	p.renderProfile(w, r, principal, nil, func(d *profileFragmentData) {
		if err != nil {
			d.Password.Error = api.ProfileErrorMessage(err)
			return
		}
		d.Password.Notice = "Kata sandi berhasil diganti. Gunakan kata sandi baru saat masuk berikutnya."
	})
}

// uploadPhoto: POST /partials/profil/photo (multipart field "photo",
// dikirim static/js/profile.js setelah dipotong ke 512×512 JPEG).
func (p *Partials) uploadPhoto(w http.ResponseWriter, r *http.Request) {
	principal, ok := principalOrError(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, api.MaxProfilePhotoBytes+(64<<10))
	if err := r.ParseMultipartForm(api.MaxProfilePhotoBytes + (64 << 10)); err != nil {
		p.renderProfile(w, r, principal, nil, func(d *profileFragmentData) {
			d.Photo.Error = api.ProfileErrorMessage(api.ErrPhotoTooLarge)
		})
		return
	}
	file, _, err := r.FormFile("photo")
	if err != nil {
		p.renderProfile(w, r, principal, nil, func(d *profileFragmentData) { d.Photo.Error = "Pilih foto terlebih dahulu." })
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, api.MaxProfilePhotoBytes+1))
	file.Close()
	if err == nil {
		_, err = p.server.UploadProfilePhoto(r.Context(), principal.UserID, data)
	}
	if err != nil && !isProfileValidation(err) {
		log.Printf("profil %s: unggah foto gagal: %v", principal.UserID, err)
	}
	p.renderProfile(w, r, principal, nil, func(d *profileFragmentData) {
		if err != nil {
			d.Photo.Error = api.ProfileErrorMessage(err)
			return
		}
		d.Photo.Notice = "Foto profil diperbarui."
	})
}

// deletePhoto: DELETE /partials/profil/photo
func (p *Partials) deletePhoto(w http.ResponseWriter, r *http.Request) {
	principal, ok := principalOrError(w, r)
	if !ok {
		return
	}
	removed, err := p.server.DeleteProfilePhoto(r.Context(), principal.UserID)
	if err != nil {
		log.Printf("profil %s: hapus foto gagal: %v", principal.UserID, err)
	}
	p.renderProfile(w, r, principal, nil, func(d *profileFragmentData) {
		switch {
		case err != nil:
			d.Photo.Error = "Foto profil gagal dihapus."
		case !removed:
			d.Photo.Notice = "Akun ini memang belum memiliki foto profil."
		default:
			d.Photo.Notice = "Foto profil berhasil dihapus."
		}
	})
}

// isProfileValidation: error input pengguna (tidak perlu dicatat di log).
func isProfileValidation(err error) bool {
	for _, target := range []error{
		api.ErrProfileName, api.ErrProfileNIDN, api.ErrProfileEmail, api.ErrProfilePhone,
		api.ErrPhotoInvalid, api.ErrPhotoTooLarge, api.ErrPhotoStorageDisabled,
	} {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}
