package controller

import (
	"html/template"
	"net/http"
	"path/filepath"
	"strings"

	"dash.algorithmics/internal/api"
	"dash.algorithmics/internal/model"
	"dash.algorithmics/internal/security"
	"github.com/gorilla/csrf"
)

// Web merender halaman penuh (shell). Datanya dimuat htmx dari /partials/*.
type Web struct {
	templates map[string]*template.Template
	server    *api.Server
}

// NewWeb mem-parse setiap halaman bersama layout dan partial sekali saat start;
// perubahan template baru terlihat setelah restart.
func NewWeb(server *api.Server, viewDir string) (*Web, error) {
	pages := []string{"dashboard", "mahasiswa", "kelas", "jadwal", "laporan", "logs", "akses", "profil"}
	views := make(map[string]*template.Template, len(pages))
	layoutPath := filepath.Join(viewDir, "layouts", "base.html")
	sidebarPath := filepath.Join(viewDir, "partials", "sidebar.html")
	topbarPath := filepath.Join(viewDir, "partials", "topbar.html")
	toastPath := filepath.Join(viewDir, "partials", "toast.html")
	for _, page := range pages {
		parsed, err := template.ParseFiles(
			layoutPath,
			sidebarPath,
			topbarPath,
			toastPath,
			filepath.Join(viewDir, "pages", page+".html"),
		)
		if err != nil {
			return nil, err
		}
		views[page] = parsed
	}
	login, err := template.ParseFiles(filepath.Join(viewDir, "login.html"))
	if err != nil {
		return nil, err
	}
	views["login"] = login
	eggs, err := template.ParseFiles(filepath.Join(viewDir, "eggs.html"))
	if err != nil {
		return nil, err
	}
	views["eggs"] = eggs
	return &Web{templates: views, server: server}, nil
}

func (web *Web) Dashboard(w http.ResponseWriter, r *http.Request) {
	web.render(w, r, "dashboard")
}

func (web *Web) Students(w http.ResponseWriter, r *http.Request) {
	web.render(w, r, "mahasiswa")
}

func (web *Web) Classes(w http.ResponseWriter, r *http.Request) {
	web.render(w, r, "kelas")
}

func (web *Web) Schedules(w http.ResponseWriter, r *http.Request) {
	web.render(w, r, "jadwal")
}

func (web *Web) Reports(w http.ResponseWriter, r *http.Request) {
	web.render(w, r, "laporan")
}

func (web *Web) Logs(w http.ResponseWriter, r *http.Request) {
	web.render(w, r, "logs")
}

func (web *Web) Access(w http.ResponseWriter, r *http.Request) {
	web.render(w, r, "akses")
}

// Profile: GET /profil — profil akun sendiri (semua staf).
func (web *Web) Profile(w http.ResponseWriter, r *http.Request) {
	web.render(w, r, "profil")
}

func (web *Web) Eggs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := web.templates["eggs"].ExecuteTemplate(w, "eggs", nil); err != nil {
		http.Error(w, "Gagal merender halaman.", http.StatusInternalServerError)
	}
}

func (web *Web) render(w http.ResponseWriter, r *http.Request, pageName string) {
	user, ok := security.PrincipalFromContext(r.Context())
	if !ok {
		http.Error(w, "Autentikasi pengguna diperlukan.", http.StatusUnauthorized)
		return
	}
	if (pageName == "akses" && user.Role != "administrator") ||
		(pageName == "jadwal" && user.Role != "administrator" && user.Role != "dosen") {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	roleClasses := strings.Join(user.ClassIDs, ",")
	data := model.NewPage(pageName, user.Role, user.DisplayName, roleClasses, csrf.Token(r))
	data.PhotoURL = api.ImageURL(user.PhotoKey)
	if pageName == "mahasiswa" || pageName == "logs" {
		classes, err := web.server.ClassOptions(r.Context(), user.Role, user.ClassIDs)
		if err != nil {
			http.Error(w, "Gagal memuat pilihan kelas.", http.StatusInternalServerError)
			return
		}
		for _, class := range classes {
			data.Classes = append(data.Classes, model.ClassOption{ID: class.ID, Name: class.Name})
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := web.templates[pageName].ExecuteTemplate(w, "layout", data); err != nil {
		http.Error(w, "Gagal merender halaman.", http.StatusInternalServerError)
	}
}

func (web *Web) LoginPage(w http.ResponseWriter, r *http.Request, errorMessage, nextURL string) {
	data := model.NewPage("dashboard", "administrator", "", "", csrf.Token(r))
	data.Title = "Login | Institut Teknologi Bacharuddin Jusuf Habibie"
	data.PageLabel = "Login"
	data.LoginError = errorMessage
	data.NextURL = nextURL
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := web.templates["login"].ExecuteTemplate(w, "login", data); err != nil {
		http.Error(w, "Gagal merender halaman login.", http.StatusInternalServerError)
	}
}
