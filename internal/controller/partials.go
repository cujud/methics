package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"dash.algorithmics/internal/api"
	"dash.algorithmics/internal/security"
	"dash.algorithmics/internal/store"
)

// Partials merender fragment HTML (htmx) untuk pembaruan sebagian halaman.
// Datanya diambil dari query/logika ber-scope role di api.Server agar tidak ada
// duplikasi query maupun aturan validasi antara endpoint JSON dan fragment.
type Partials struct {
	server    *api.Server
	templates *template.Template
}

func NewPartials(server *api.Server, viewDir string) (*Partials, error) {
	files, err := filepath.Glob(filepath.Join(viewDir, "fragments", "*.html"))
	if err != nil {
		return nil, err
	}
	funcs := template.FuncMap{
		"initials":     initials,
		"statusClass":  statusClass,
		"confidence":   formatConfidence,
		"reviewReason": reviewReasonLabel,
		"inc":          func(i int) int { return i + 1 },
	}
	templates, err := template.New("fragments").Funcs(funcs).ParseFiles(files...)
	if err != nil {
		return nil, err
	}
	return &Partials{server: server, templates: templates}, nil
}

// Handler mendaftarkan seluruh endpoint fragment. Wajib dipasang di belakang
// middleware session karena fragment memakai principal dari context.
func (p *Partials) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /partials/dashboard", p.dashboard)
	mux.HandleFunc("GET /partials/device-status", p.deviceStatus)
	mux.HandleFunc("GET /partials/kelas", p.kelas)
	mux.HandleFunc("POST /partials/kelas", p.createClass)
	mux.HandleFunc("DELETE /partials/kelas/{classID}", p.deleteClass)
	mux.HandleFunc("GET /partials/laporan", p.laporan)
	mux.HandleFunc("GET /partials/mahasiswa", p.mahasiswa)
	mux.HandleFunc("GET /partials/mahasiswa/form", p.mahasiswaForm)
	mux.HandleFunc("POST /partials/mahasiswa/students", p.createStudent)
	mux.HandleFunc("POST /partials/mahasiswa/{nim}/face-template", p.enrollFace)
	mux.HandleFunc("DELETE /partials/mahasiswa/{nim}/face-template", p.deleteFaceEnrollment)
	mux.HandleFunc("DELETE /partials/mahasiswa/{nim}", p.deleteStudent)
	mux.HandleFunc("GET /partials/akses/staff", p.staff)
	mux.HandleFunc("POST /partials/akses/lecturers", p.createLecturer)
	mux.HandleFunc("DELETE /partials/akses/staff/{id}", p.deleteStaff)
	mux.HandleFunc("GET /partials/logs", p.logs)
	mux.HandleFunc("GET /partials/profil", p.profile)
	mux.HandleFunc("POST /partials/profil", p.updateProfile)
	mux.HandleFunc("POST /partials/profil/password", p.changePassword)
	mux.HandleFunc("POST /partials/profil/photo", p.uploadPhoto)
	mux.HandleFunc("DELETE /partials/profil/photo", p.deletePhoto)
	return mux
}

func principalOrError(w http.ResponseWriter, r *http.Request) (security.Principal, bool) {
	principal, ok := security.PrincipalFromContext(r.Context())
	if !ok {
		http.Error(w, "Autentikasi pengguna diperlukan.", http.StatusUnauthorized)
		return security.Principal{}, false
	}
	return principal, true
}

func (p *Partials) render(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := p.templates.ExecuteTemplate(w, name, data); err != nil {
		http.Error(w, "Gagal merender data.", http.StatusInternalServerError)
	}
}

type kelasFragmentData struct {
	Summary struct {
		Classes  int
		Students int
		Enrolled int
		Present  int
	}
	Classes []api.ClassRow
	Role    string
	Notice  string
	Error   string
	Form    struct {
		ID   string
		Name string
	}
}

func (p *Partials) kelas(w http.ResponseWriter, r *http.Request) {
	principal, ok := principalOrError(w, r)
	if !ok {
		return
	}
	p.renderKelas(w, r, principal, "", "", "", "")
}

func (p *Partials) renderKelas(w http.ResponseWriter, r *http.Request, principal security.Principal, notice, errMessage, classID, className string) {
	ctx := r.Context()
	rows, err := p.server.ClassRows(ctx, principal.Role, principal.ClassIDs)
	if err != nil {
		http.Error(w, "Gagal memuat data kelas.", http.StatusInternalServerError)
		return
	}
	students, err := p.server.StudentCount(ctx, principal.Role, principal.ClassIDs)
	if err != nil {
		http.Error(w, "Gagal menghitung mahasiswa.", http.StatusInternalServerError)
		return
	}
	enrolled, err := p.server.TemplateCount(ctx, principal.Role, principal.ClassIDs)
	if err != nil {
		http.Error(w, "Gagal menghitung profil wajah.", http.StatusInternalServerError)
		return
	}

	data := kelasFragmentData{Classes: rows, Role: principal.Role, Notice: notice, Error: errMessage}
	data.Form.ID = classID
	data.Form.Name = className
	data.Summary.Classes = len(rows)
	data.Summary.Students = students
	data.Summary.Enrolled = enrolled
	for _, row := range rows {
		data.Summary.Present += row.Present
	}
	p.render(w, "kelas_fragment", data)
}

func classManagerOrError(w http.ResponseWriter, r *http.Request) (security.Principal, bool) {
	principal, ok := principalOrError(w, r)
	if !ok {
		return principal, false
	}
	if principal.Role != "administrator" && principal.Role != "dosen" {
		http.Error(w, "Hanya administrator atau dosen yang dapat mengelola kelas.", http.StatusForbidden)
		return principal, false
	}
	return principal, true
}

func (p *Partials) createClass(w http.ResponseWriter, r *http.Request) {
	principal, ok := classManagerOrError(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil {
		p.renderKelas(w, r, principal, "", "Formulir kelas tidak valid atau terlalu besar.", "", "")
		return
	}
	classID := strings.ToUpper(strings.TrimSpace(r.PostFormValue("classID")))
	className := strings.TrimSpace(r.PostFormValue("name"))
	if err := p.server.CreateClass(r.Context(), principal.UserID, principal.Role, classID, className); err != nil {
		p.renderKelas(w, r, principal, "", api.ClassManagementErrorMessage(err), classID, className)
		return
	}
	notice := fmt.Sprintf("Kelas %s berhasil ditambahkan.", classID)
	if err := p.setClassToast(w, notice, false); err != nil {
		http.Error(w, "Gagal menyiapkan notifikasi pengelolaan kelas.", http.StatusInternalServerError)
		return
	}
	if principal.Role == "dosen" {
		principal.ClassIDs = append(principal.ClassIDs, classID)
	}
	p.renderKelas(w, r, principal, notice, "", "", "")
}

func (p *Partials) deleteClass(w http.ResponseWriter, r *http.Request) {
	principal, ok := classManagerOrError(w, r)
	if !ok {
		return
	}
	classID := strings.ToUpper(strings.TrimSpace(r.PathValue("classID")))
	err := p.server.DeleteClass(r.Context(), principal.UserID, principal.Role, principal.ClassIDs, classID)
	if err != nil {
		message := api.ClassManagementErrorMessage(err)
		if triggerErr := p.setClassToast(w, message, true); triggerErr != nil {
			http.Error(w, "Gagal menyiapkan notifikasi pengelolaan kelas.", http.StatusInternalServerError)
			return
		}
		p.renderKelas(w, r, principal, "", message, "", "")
		return
	}
	notice := fmt.Sprintf("Kelas %s berhasil dihapus.", classID)
	if err := p.setClassToast(w, notice, false); err != nil {
		http.Error(w, "Gagal menyiapkan notifikasi pengelolaan kelas.", http.StatusInternalServerError)
		return
	}
	if principal.Role == "dosen" {
		remaining := principal.ClassIDs[:0]
		for _, id := range principal.ClassIDs {
			if !strings.EqualFold(id, classID) {
				remaining = append(remaining, id)
			}
		}
		principal.ClassIDs = remaining
	}
	p.renderKelas(w, r, principal, notice, "", "", "")
}

func (p *Partials) setClassToast(w http.ResponseWriter, message string, isError bool) error {
	trigger, err := json.Marshal(map[string]any{
		"toast": map[string]any{"message": message, "error": isError},
	})
	if err != nil {
		return err
	}
	w.Header().Set("HX-Trigger", string(trigger))
	return nil
}

type laporanBreakdownRow struct {
	Status  string
	Count   int
	Percent int
}

type laporanFragmentData struct {
	Summary struct {
		Verified       int
		Review         int
		Rejected       int
		AttendanceRate int
	}
	Breakdown []laporanBreakdownRow
	Classes   []api.ClassRow
	Events    []api.ScanEvent
}

func (p *Partials) laporan(w http.ResponseWriter, r *http.Request) {
	principal, ok := principalOrError(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	overview, err := p.server.ClassRows(ctx, principal.Role, principal.ClassIDs)
	if err != nil {
		http.Error(w, "Gagal memuat data kelas.", http.StatusInternalServerError)
		return
	}
	statuses, err := p.server.ScanStatusCounts(ctx, principal.Role, principal.ClassIDs)
	if err != nil {
		http.Error(w, "Gagal menghitung status pemindaian.", http.StatusInternalServerError)
		return
	}
	events, err := p.server.RecentEvents(ctx, principal.Role, principal.ClassIDs)
	if err != nil {
		http.Error(w, "Gagal memuat riwayat pemindaian.", http.StatusInternalServerError)
		return
	}
	students, err := p.server.StudentCount(ctx, principal.Role, principal.ClassIDs)
	if err != nil {
		http.Error(w, "Gagal menghitung mahasiswa.", http.StatusInternalServerError)
		return
	}

	present := 0
	for _, row := range overview {
		present += row.Present
	}
	rate := 0
	if students > 0 {
		rate = present * 100 / students
	}

	data := laporanFragmentData{Classes: overview, Events: events}
	data.Summary.Verified = statuses["Hadir"]
	data.Summary.Review = statuses["Perlu ditinjau"]
	data.Summary.Rejected = statuses["Ditolak"]
	data.Summary.AttendanceRate = rate

	total := statuses["Hadir"] + statuses["Perlu ditinjau"] + statuses["Ditolak"]
	for _, status := range []string{"Hadir", "Perlu ditinjau", "Ditolak"} {
		count := statuses[status]
		if count == 0 {
			continue
		}
		percent := 0
		if total > 0 {
			percent = int(float64(count)/float64(total)*100 + 0.5)
		}
		data.Breakdown = append(data.Breakdown, laporanBreakdownRow{Status: status, Count: count, Percent: percent})
	}
	p.render(w, "laporan_fragment", data)
}

type mahasiswaRow struct {
	StudentNIM          string
	StudentName         string
	StudentPhotoURL     string
	ClassID             string
	ClassName           string
	FaceEnrollmentKnown bool
	FaceEnrolled        bool
	FaceImageURL        string
	FaceImageURLs       []string
	FaceTemplates       int
	Status              string
}

type mahasiswaFragmentData struct {
	Role                    string
	Total                   int
	Enrolled                int
	ClassCount              int
	FaceEnrollmentAvailable bool
	Rows                    []mahasiswaRow
	EmptyText               string
	Notice                  string
	Error                   string
}

func (p *Partials) mahasiswaRoster(ctx context.Context, principal security.Principal, query, classFilter, notice, errMessage string) (mahasiswaFragmentData, error) {
	entries, faceEnrollmentAvailable, err := p.server.RosterForDisplay(ctx, principal.Role, principal.ClassIDs)
	if err != nil {
		return mahasiswaFragmentData{}, err
	}
	classes, err := p.server.DashboardClassRows(ctx, principal.Role, principal.ClassIDs)
	if err != nil {
		return mahasiswaFragmentData{}, err
	}

	data := mahasiswaFragmentData{
		Role: principal.Role, ClassCount: len(classes), Notice: notice, Error: errMessage,
		FaceEnrollmentAvailable: faceEnrollmentAvailable,
	}
	data.Total = len(entries)
	for _, entry := range entries {
		if entry.FaceEnrolled {
			data.Enrolled++
		}
	}

	needle := strings.ToLower(strings.TrimSpace(query))
	filtering := needle != "" || (classFilter != "" && classFilter != "all")
	for _, entry := range entries {
		if classFilter != "" && classFilter != "all" && entry.ClassID != classFilter {
			continue
		}
		if needle != "" && !strings.Contains(strings.ToLower(entry.StudentName+" "+entry.StudentNIM), needle) {
			continue
		}
		data.Rows = append(data.Rows, mahasiswaRow{
			StudentNIM: entry.StudentNIM, StudentName: entry.StudentName,
			StudentPhotoURL: entry.StudentPhotoURL,
			ClassID:         entry.ClassID, ClassName: entry.ClassName,
			FaceEnrollmentKnown: entry.FaceEnrollmentKnown, FaceEnrolled: entry.FaceEnrolled, FaceImageURL: entry.FaceImageURL,
			FaceImageURLs: entry.FaceImageURLs, FaceTemplates: entry.FaceTemplates, Status: entry.Status,
		})
	}
	if len(data.Rows) == 0 {
		if filtering {
			data.EmptyText = "Tidak ada mahasiswa yang cocok."
		} else {
			data.EmptyText = "Belum ada mahasiswa untuk ditampilkan."
		}
	}
	return data, nil
}

func (p *Partials) mahasiswa(w http.ResponseWriter, r *http.Request) {
	principal, ok := principalOrError(w, r)
	if !ok {
		return
	}
	data, err := p.mahasiswaRoster(r.Context(), principal, r.URL.Query().Get("q"), r.URL.Query().Get("class"), "", "")
	if err != nil {
		http.Error(w, "Daftar mahasiswa tidak dapat dimuat.", http.StatusInternalServerError)
		return
	}
	p.render(w, "mahasiswa_fragment", data)
}

type studentFormData struct {
	Name    string
	NIM     string
	ClassID string
	Classes []api.ClassRow
	Notice  string
	Error   string
}

func (p *Partials) studentForm(w http.ResponseWriter, r *http.Request, principal security.Principal, data studentFormData) {
	classes, err := p.server.ClassRows(r.Context(), principal.Role, principal.ClassIDs)
	if err != nil {
		http.Error(w, "Gagal memuat data kelas.", http.StatusInternalServerError)
		return
	}
	data.Classes = classes
	p.render(w, "student_form", data)
}

func (p *Partials) mahasiswaForm(w http.ResponseWriter, r *http.Request) {
	principal, ok := principalOrError(w, r)
	if !ok {
		return
	}
	if principal.Role != "administrator" {
		http.Error(w, "Hanya administrator yang dapat mendaftarkan mahasiswa.", http.StatusForbidden)
		return
	}
	p.studentForm(w, r, principal, studentFormData{})
}

func (p *Partials) createStudent(w http.ResponseWriter, r *http.Request) {
	principal, ok := principalOrError(w, r)
	if !ok {
		return
	}
	if principal.Role != "administrator" {
		http.Error(w, "Hanya administrator yang dapat mendaftarkan mahasiswa.", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Formulir tidak valid.", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.PostFormValue("name"))
	nim := strings.TrimSpace(r.PostFormValue("nim"))
	classID := strings.TrimSpace(r.PostFormValue("classId"))
	mobilePassword := r.PostFormValue("mobilePassword")

	if _, err := p.server.CreateStudent(r.Context(), name, nim, classID, mobilePassword); err != nil {
		message := "Mahasiswa gagal disimpan."
		switch {
		case errors.Is(err, api.ErrMissingFields):
			message = "Nama, NIM, kelas, dan kata sandi aplikasi wajib diisi."
		case errors.Is(err, api.ErrInvalidNIM):
			message = "NIM harus berisi 1–20 karakter berupa huruf, angka, titik, garis bawah, atau tanda hubung."
		case errors.Is(err, store.ErrInvalidMobilePassword):
			message = "Kata sandi aplikasi harus berisi minimal 12 karakter."
		case errors.Is(err, api.ErrStudentExists):
			message = "NIM sudah terdaftar."
		case errors.Is(err, api.ErrInvalidClass):
			message = "Kelas tidak ditemukan."
		}
		p.studentForm(w, r, principal, studentFormData{Name: name, NIM: nim, ClassID: classID, Error: message})
		return
	}

	trigger, err := json.Marshal(map[string]any{
		"student-created": map[string]string{
			"message": fmt.Sprintf("Mahasiswa %s berhasil ditambahkan.", name),
		},
	})
	if err != nil {
		http.Error(w, "Gagal menyiapkan respons pendaftaran mahasiswa.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("HX-Trigger-After-Swap", string(trigger))
	p.studentForm(w, r, principal, studentFormData{
		Notice: "Mahasiswa berhasil disimpan. Memuat daftar mahasiswa...",
	})
}

func (p *Partials) enrollFace(w http.ResponseWriter, r *http.Request) {
	principal, ok := principalOrError(w, r)
	if !ok {
		return
	}
	if principal.Role != "administrator" {
		http.Error(w, "Hanya administrator yang dapat mendaftarkan data wajah.", http.StatusForbidden)
		return
	}
	ctx := r.Context()
	nim := strings.ToUpper(strings.TrimSpace(r.PathValue("nim")))
	log.Printf("enrollment request received for %s", nim)

	var notice, errMessage, conflictNIM string
	possibleDuplicate := false
	if video, err := api.ReadEnrollVideo(w, r); err != nil {
		errMessage = err.Error()
		log.Printf("enrollment %s request rejected before face service: %v", nim, err)
	} else if result, err := p.server.EnrollFaceVideo(ctx, nim, video, r.FormValue("confirm_twin_of")); err != nil {
		errMessage = api.EnrollErrorMessage(err, result)
		status, _ := result["status"].(string)
		possibleDuplicate = status == "possible_duplicate"
		conflictNIM, _ = result["conflictNim"].(string)
	} else {
		notice = fmt.Sprintf("Data wajah untuk NIM %s berhasil disimpan.", nim)
	}

	toastMessage := notice
	if errMessage != "" {
		toastMessage = errMessage
	}
	if toastMessage != "" {
		toastData := map[string]any{"message": toastMessage, "error": errMessage != ""}
		if possibleDuplicate {
			toastData["possibleDuplicate"] = true
			toastData["conflictNim"] = conflictNIM
		}
		trigger, err := json.Marshal(map[string]any{"toast": toastData})
		if err != nil {
			http.Error(w, "Gagal menyiapkan notifikasi enrollment.", http.StatusInternalServerError)
			return
		}
		w.Header().Set("HX-Trigger", string(trigger))
	}
	data, err := p.mahasiswaRoster(ctx, principal, r.FormValue("q"), r.FormValue("class"), notice, errMessage)
	if err != nil {
		http.Error(w, "Daftar mahasiswa tidak dapat dimuat.", http.StatusInternalServerError)
		return
	}
	p.render(w, "mahasiswa_fragment", data)
}

type dashboardScanRow struct {
	StudentName  string
	StudentNIM   string
	ClassID      string
	ScannedAt    string
	Verification string
	Status       string
	DeviceID     string
}

type dashboardFragmentData struct {
	Students               int
	Classes                int
	ClassCodes             string
	Verified               int
	Review                 int
	FaceTemplates          int
	FaceTemplatesAvailable bool
	ClassRows              []api.ClassRow
	PresentTotal           int
	StudentTotal           int
	DeviceOnline           bool
	DeviceLastSeen         string
	FaceOnline             bool
	FaceProvider           string
	Rows                   []dashboardScanRow
}

type deviceStatusFragmentData struct {
	DeviceOnline   bool
	DeviceLastSeen string
}

func (p *Partials) deviceStatus(w http.ResponseWriter, r *http.Request) {
	if _, ok := principalOrError(w, r); !ok {
		return
	}
	online, lastSeen, err := p.server.DeviceStatus(r.Context())
	if err != nil {
		http.Error(w, "Gagal membaca status perangkat.", http.StatusInternalServerError)
		return
	}
	p.render(w, "device_status_fragment", deviceStatusFragmentData{
		DeviceOnline: online, DeviceLastSeen: lastSeen,
	})
}

func (p *Partials) dashboard(w http.ResponseWriter, r *http.Request) {
	principal, ok := principalOrError(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	classes, err := p.server.DashboardClassRows(ctx, principal.Role, principal.ClassIDs)
	if err != nil {
		http.Error(w, "Gagal memuat data kelas.", http.StatusInternalServerError)
		return
	}
	students, err := p.server.StudentCount(ctx, principal.Role, principal.ClassIDs)
	if err != nil {
		http.Error(w, "Gagal menghitung mahasiswa.", http.StatusInternalServerError)
		return
	}
	statuses, err := p.server.ScanStatusCounts(ctx, principal.Role, principal.ClassIDs)
	if err != nil {
		http.Error(w, "Gagal menghitung hasil pemindaian.", http.StatusInternalServerError)
		return
	}
	events, err := p.server.RecentEvents(ctx, principal.Role, principal.ClassIDs)
	if err != nil {
		http.Error(w, "Gagal memuat riwayat pemindaian.", http.StatusInternalServerError)
		return
	}
	deviceOnline, deviceLastSeen, err := p.server.DeviceStatus(ctx)
	if err != nil {
		http.Error(w, "Gagal membaca status perangkat.", http.StatusInternalServerError)
		return
	}
	faceOnline, faceProvider := p.server.FaceStatus(ctx)
	var templates int
	var templatesErr error
	if faceOnline {
		templates, templatesErr = p.server.TemplateCount(ctx, principal.Role, principal.ClassIDs)
	}
	faceTemplatesAvailable := faceOnline && templatesErr == nil
	if templatesErr != nil {
		log.Printf("dashboard face enrollment count unavailable: %v", templatesErr)
		faceProvider = "Status enrollment tidak tersedia; periksa token methics-face"
	} else if !faceOnline {
		faceProvider = "Status enrollment tidak tersedia; methics-face offline"
	}

	data := dashboardFragmentData{
		Students: students, Classes: len(classes), ClassCodes: classCodes(classes),
		Verified: statuses["Hadir"], Review: statuses["Perlu ditinjau"], FaceTemplates: templates,
		FaceTemplatesAvailable: faceTemplatesAvailable, ClassRows: classes, DeviceOnline: deviceOnline,
		DeviceLastSeen: deviceLastSeen, FaceOnline: faceOnline, FaceProvider: faceProvider,
	}
	for _, row := range classes {
		data.PresentTotal += row.Present
		data.StudentTotal += row.StudentCount
	}
	for index, event := range events {
		if index >= 8 {
			break
		}
		scannedAt := event.ScannedAt
		verification := "Tidak terverifikasi"
		if event.FaceVerified {
			verification = "Wajah dikenali"
		} else if event.Status == "Perlu ditinjau" {
			verification = "Perlu diperiksa"
		}
		data.Rows = append(data.Rows, dashboardScanRow{
			StudentName: event.StudentName, StudentNIM: event.StudentNIM, ClassID: event.ClassID,
			ScannedAt: clock(&scannedAt), Verification: verification,
			Status: event.Status, DeviceID: event.DeviceID,
		})
	}
	p.render(w, "dashboard_fragment", data)
}

func classCodes(classes []api.ClassRow) string {
	codes := make([]string, 0, len(classes))
	for _, row := range classes {
		codes = append(codes, row.ID)
	}
	return strings.Join(codes, " · ")
}

func clock(value *string) string {
	if value == nil || *value == "" {
		return "--:--"
	}
	parsed, err := time.Parse(time.RFC3339, *value)
	if err != nil {
		return "--:--"
	}
	return parsed.Local().Format("15:04")
}

func verificationLabel(entry api.RosterEntry) string {
	switch {
	case entry.FaceVerified:
		return "Wajah dikenali"
	case entry.FaceEnrolled:
		return "Data wajah tersedia"
	default:
		return "Belum terdaftar"
	}
}

// initials membuat inisial avatar: huruf pertama dari maksimal dua kata.
func initials(name string) string {
	result := make([]rune, 0, 2)
	for _, field := range strings.Fields(name) {
		for _, r := range field {
			result = append(result, unicode.ToUpper(r))
			break
		}
		if len(result) == 2 {
			break
		}
	}
	return string(result)
}

func statusClass(status string) string {
	switch strings.ToLower(status) {
	case "hadir":
		return "present"
	case "perlu ditinjau":
		return "late"
	case "ditolak":
		return "absent"
	default:
		return ""
	}
}

func formatConfidence(value float64) string {
	if value == 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", value*100)
}

func reviewReasonLabel(reason string) string {
	switch reason {
	case "":
		return "-"
	case "attendance_already_exists":
		return "Absensi untuk pertemuan ini sudah tercatat."
	case "face_no_match":
		return "Wajah belum dikenali."
	case "schedule_unavailable":
		return "Jadwal untuk alat ini tidak tersedia."
	case "student_not_registered":
		return "Mahasiswa belum terdaftar."
	case "student_class_mismatch":
		return "Mahasiswa tidak terdaftar di kelas ini."
	case "no_candidate_in_class":
		return "Wajah belum cocok dengan mahasiswa di kelas ini."
	case "secondary_verification_required":
		return "Perlu pemeriksaan lebih lanjut."
	default:
		return "Perlu pemeriksaan lebih lanjut."
	}
}

type logsFragmentData struct {
	Summary struct {
		Total    int
		Verified int
		Review   int
		Rejected int
	}
	Events     []api.ScanEvent
	EventCount int
	Filtered   bool
	EmptyText  string
	Activities []api.ActivityEvent
}

func (p *Partials) logs(w http.ResponseWriter, r *http.Request) {
	principal, ok := principalOrError(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	statusFilter := strings.TrimSpace(r.URL.Query().Get("status"))
	classFilter := strings.TrimSpace(r.URL.Query().Get("class"))
	search := strings.TrimSpace(r.URL.Query().Get("q"))

	statuses, err := p.server.AllScanStatusCounts(ctx, principal.Role, principal.ClassIDs)
	if err != nil {
		http.Error(w, "Gagal menghitung status pemindaian.", http.StatusInternalServerError)
		return
	}

	events, err := p.server.AllScanEvents(ctx, principal.Role, principal.ClassIDs, statusFilter, classFilter, search)
	if err != nil {
		http.Error(w, "Gagal memuat riwayat pemindaian.", http.StatusInternalServerError)
		return
	}
	activities, err := p.server.DashboardActivities(ctx, principal.Role, principal.UserID)
	if err != nil {
		http.Error(w, "Gagal memuat aktivitas dashboard.", http.StatusInternalServerError)
		return
	}

	filtered := (statusFilter != "" && statusFilter != "all") || (classFilter != "" && classFilter != "all") || search != ""

	data := logsFragmentData{
		Events:     events,
		EventCount: len(events),
		Filtered:   filtered,
		Activities: activities,
	}
	data.Summary.Total = statuses["Hadir"] + statuses["Perlu ditinjau"] + statuses["Ditolak"]
	data.Summary.Verified = statuses["Hadir"]
	data.Summary.Review = statuses["Perlu ditinjau"]
	data.Summary.Rejected = statuses["Ditolak"]

	if len(events) == 0 {
		if filtered {
			data.EmptyText = "Tidak ada riwayat pemindaian yang cocok dengan pilihan ini."
		} else {
			data.EmptyText = "Belum ada riwayat pemindaian."
		}
	}

	p.render(w, "logs_fragment", data)
}
