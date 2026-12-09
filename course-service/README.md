# Service mata kuliah dan jadwal

Service Rust ini mengelola katalog mata kuliah MVP dan jadwal kelas berulang.
Aplikasi Go tetap menjadi satu-satunya pintu masuk: dashboard dan aplikasi
mobile mengakses Go, lalu Go meneruskan permintaan yang terautentikasi ke
service ini.

## Menjalankan lokal

Persyaratan: Rust stable, MongoDB, dan konfigurasi database yang sama dengan
Go. Salin `.env.example` di root proyek menjadi `.env`, atur `MONGODB_URI`,
`MONGODB_DATABASE`, dan `COURSE_SERVICE_TOKEN` acak minimal 32 karakter. Token
di Go dan Rust harus sama persis.

Dari root repository, jalankan service Rust:

```powershell
cd course-service
cargo run
```

Alamat bind default adalah `127.0.0.1:8091`. Di terminal lain, jalankan Go dari
root repository. Go membaca `COURSE_SERVICE_URL` dan `COURSE_SERVICE_TOKEN`
dari `.env` root. Jika service berjalan di host atau container berbeda, bind
Rust hanya ke alamat jaringan privat dan arahkan URL Go ke alamat tersebut;
jangan paparkan service ini ke internet.

## Kepemilikan dan data

Kedua service terhubung ke database MongoDB yang sama, tetapi Rust memiliki
koleksi:

- `course_catalog`
- `course_schedules`
- `course_schedule_changes`

Go memiliki data mahasiswa, staf, kelas, perangkat, semester, dan absensi. Rust
membaca data kelas dan perangkat untuk validasi, tetapi tidak menulis ke
koleksi-koleksi milik Go tersebut. Saat startup, Rust memigrasikan dokumen lama
dari koleksi `schedules` milik Go secara idempoten. Pertahankan koleksi lama
sampai migrasi terverifikasi di database tujuan.

Katalog awal berisi `SC` (Sistem Cerdas), `SE` (Software Engineer), dan `IOT`
(Internet of Things). Administrator dapat menambahkan mata kuliah dari halaman
`/jadwal`; kode harus unik dan 1-20 karakter (huruf, angka, `_`, `-`), nama
1-120 karakter. Dosen dapat memakai mata kuliah aktif saat menyusun jadwal,
tetapi hanya administrator yang dapat mengubah katalog. Mata kuliah hanya dapat
dihapus permanen jika belum digunakan oleh jadwal mana pun. Untuk MVP ini,
mahasiswa melihat semua mata kuliah aktif yang dijadwalkan untuk kelasnya;
pendaftaran mata kuliah individual belum dimodelkan.

## Alur API

API internal Rust menggunakan autentikasi `COURSE_SERVICE_TOKEN`. Go
meneruskan role staf yang telah terautentikasi beserta penugasan kelas melalui
header internal. Client harus menggunakan route Go:

- `GET /api/v1/courses`
- `POST /api/v1/courses` (administrator)
- `DELETE /api/v1/courses/{id}` (administrator; ditolak jika mata kuliah telah digunakan)
- `GET|POST /api/v1/schedules`
- `GET|PUT|DELETE /api/v1/schedules/{id}`
- `POST /api/v1/schedules/{id}/reschedule`

Jadwal berulang setiap minggu. Penjadwalan ulang membuat pengecualian untuk
tanggal tertentu beserta catatan audit tanpa mengubah pola mingguan. Pertemuan
pada tanggal semula dilewati dan tanggal pengganti ditampilkan ke aplikasi
mobile. Jadwal mingguan atau pengganti yang bertabrakan di kelas dan semester
yang sama akan ditolak.

## Validasi

```powershell
cargo fmt --check
cargo check
```

Di Windows, `cargo check` memerlukan linker MSVC dan library Windows SDK
(termasuk `kernel32.lib`). Jika library tersebut belum tersedia, pasang Windows
10/11 SDK melalui Visual Studio Installer, lalu jalankan ulang pemeriksaan dari
Developer PowerShell atau shell yang diinisialisasi dengan `vcvars64.bat`.
