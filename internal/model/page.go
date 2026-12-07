package model

import (
	"strings"
	"time"
	"unicode"
)

type Page struct {
	Title       string
	PageLabel   string
	Page        string
	Active      string
	Role        string
	RoleName    string
	UserName    string
	TeacherName string
	RoleClasses string
	CSRFToken   string
	Classes     []ClassOption
	LoginError  string
	NextURL     string
	Today       string
	// PhotoURL adalah foto profil staf yang login (kosong = tampilkan inisial).
	PhotoURL string
	Initials string
}

type ClassOption struct {
	ID   string
	Name string
}

// NewPage menyiapkan data tampilan halaman. Role tak dikenal ditampilkan
// sebagai administrator hanya untuk label; otorisasi tetap memakai Principal.
// TeacherName masih nilai contoh (hanya dipakai atribut data-teacher-name).
func NewPage(page, role string, userName, roleClasses, csrfToken string) Page {
	pageTitles := map[string]string{
		"dashboard": "Dashboard absensi",
		"mahasiswa": "Mahasiswa",
		"kelas":     "Kelas",
		"jadwal":    "Jadwal mata kuliah",
		"laporan":   "Laporan absensi",
		"logs":      "Log pemindaian",
		"akses":     "Akses & pengguna",
		"profil":    "Profil saya",
	}
	roleNames := map[string]string{
		"administrator": "Administrator",
		"dosen":         "Dosen",
	}
	if _, ok := pageTitles[page]; !ok {
		page = "dashboard"
	}
	if _, ok := roleNames[role]; !ok {
		role = "administrator"
	}
	now := time.Now()
	weekdays := []string{"Minggu", "Senin", "Selasa", "Rabu", "Kamis", "Jumat", "Sabtu"}
	months := []string{"Januari", "Februari", "Maret", "April", "Mei", "Juni", "Juli", "Agustus", "September", "Oktober", "November", "Desember"}
	return Page{
		Title:       pageTitles[page] + " | Institut Teknologi Bacharuddin Jusuf Habibie",
		PageLabel:   pageTitles[page],
		Page:        page,
		Active:      page,
		Role:        role,
		RoleName:    roleNames[role],
		UserName:    userName,
		Initials:    Initials(userName),
		TeacherName: "Dr. Rina Wibowo",
		RoleClasses: roleClasses,
		CSRFToken:   csrfToken,
		Today:       weekdays[now.Weekday()] + ", " + now.Format("02") + " " + months[now.Month()-1] + " " + now.Format("2006"),
	}
}

// Initials mengambil huruf pertama dari dua kata pertama nama (avatar tanpa foto).
func Initials(name string) string {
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
	if len(result) == 0 {
		return "?"
	}
	return string(result)
}
