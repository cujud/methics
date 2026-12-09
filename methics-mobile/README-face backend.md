# Face Detection (SCRFD) & Face Recognition (ArcFace) Pipeline

Pipeline pengenalan wajah lengkap berbasis Python dan OpenVINO (dengan fallback ONNX Runtime) yang terintegrasi dengan **Hugging Face Hub** ([AkihikoSaburo/methics](https://huggingface.co/AkihikoSaburo/methics)):
1. **Face Detection**: `scrfd_2.5g_bnkps.onnx` (default, SCRFD 2.5GF ringan dengan 5-point facial landmarks) & `scrfd_10g.onnx` / `scrfd_10g_bnkps.onnx`.
2. **Face Alignment**: Melakukan transformasi kesamaan (similarity transformation via Umeyama/affine) 5-point landmarks ke ruang koordinat kanonikal ArcFace `(112, 112)`.
3. **Face Recognition**: `arcface_r50_fp16.onnx` (ResNet-50 ArcFace, default) untuk menghasilkan feature embedding 512 dimensi ter-normalisasi L2. `arcface_webface42m.onnx` (ResNet-100) tersedia sebagai kandidat, lihat [`docs/benchmark-model.md`](docs/benchmark-model.md).
4. **Database Embedding**: PostgreSQL + pgvector menyimpan NIM + embedding. Identifikasi 1:N dilakukan di service ini; vektor tidak pernah dikirim keluar.
5. **Hugging Face Model Manager**: Mengunduh model secara on-demand, caching lokal otomatis, dan listing model langsung dari repo Hugging Face secara real-time.
6. **REST API**: Semua fungsi diakses melalui endpoint FastAPI (tanpa webcam/GUI).

Dokumentasi lain:
- [`docs/web-service.md`](docs/web-service.md): panduan integrasi untuk tim web service.
- [`docs/penjelasan.md`](docs/penjelasan.md): penjelasan alur sistem (pendamping SRS).
- [`docs/konfirmasi.md`](docs/konfirmasi.md): keputusan alur absensi (QR, kembar).
- [`docs/benchmark-model.md`](docs/benchmark-model.md): hasil benchmark & pemilihan model.

---

## 1. Setup Conda Profile & Instalasi Library

Gunakan profil conda `face_rec` yang telah dibuat:

```bash
conda activate face_rec
```

Atau instalasi dependencies secara manual jika dibutuhkan:
```bash
pip install -r requirements.txt
```

---

## 2. Struktur Direktori

```text
FaceRecognition/
├── models_config.json          # Konfigurasi model, default, metadata & threshold
├── models/                     # Cache lokal model ONNX (auto-download dari Hugging Face)
│   ├── face_detection/
│   │   ├── scrfd_2.5g_bnkps.onnx   # Default face detector
│   │   └── scrfd_10g.onnx
│   └── face_recognition/
│       ├── arcface_r50_fp16.onnx     # Default (ResNet-50)
│       └── arcface_webface42m.onnx   # Kandidat (ResNet-100)
├── app/                        # Lapisan HTTP (FastAPI)
│   ├── main.py                 # App, lifespan (load model), CORS, mount router
│   ├── deps.py                 # Auth Bearer token, akses pipeline, decode/encode gambar
│   ├── schemas.py              # Pydantic request/response
│   └── routers/                # system (/health), models, identify, register, subjects
├── src/                        # Logika inti (tanpa FastAPI)
│   ├── __init__.py             # Re-export API package (`from src import ...`)
│   ├── config.py               # Pengaturan konfigurasi & environment variable
│   ├── inference/
│   │   ├── backend.py          # Runtime: OpenVINO (utama) → ONNX Runtime (fallback)
│   │   ├── model_manager.py    # Hugging Face Hub downloader, caching & model catalog
│   │   ├── detectors/          # base.py (interface Detector) + scrfd.py (SCRFD, 5 landmarks)
│   │   └── recognizers/        # base.py (interface Recognizer) + arcface.py (512-d L2 normalized)
│   ├── face/
│   │   ├── geometry.py         # Reference landmarks ArcFace, NMS, letterbox
│   │   ├── selector.py         # Pemilihan wajah utama (ukuran + sentralitas)
│   │   ├── quality.py          # Cek kualitas wajah saat register (ukuran, blur, pose)
│   │   ├── aligner.py          # FaceAligner canonical 112x112 (5-pts similarity transform)
│   │   └── pipeline.py         # FacePipeline orchestrator & singleton
│   ├── enrollment/             # Register dari foto/video (service.py, video_reader.py)
│   ├── identification/         # Identifikasi 1:N + penentuan status (service.py)
│   └── db/                     # PostgreSQL + pgvector (schema.sql, pool.py, repository.py)
├── tests/                      # Tes pytest (fake pipeline + fake repo, tanpa model/DB)
├── docs/                       # Dokumentasi tambahan
├── main.py                     # CLI entrypoint — API launcher & model management
├── Dockerfile                  # Multi-stage production container build
├── docker-compose.yml          # Container orchestration config
├── requirements.txt            # Daftar library yang dibutuhkan
└── README.md                   # Dokumentasi penggunaan
```

---

## 3. Manajemen Model dari Hugging Face Hub

Proyek ini terhubung langsung ke repository Hugging Face: **`AkihikoSaburo/methics`**.
File `.onnx` tidak perlu dimasukkan ke Git manual; pipeline akan mengunduhnya secara otomatis saat pertama kali dipanggil.

### Melihat Daftar Model yang Tersedia:
```bash
python main.py --list-models
```
*Perintah ini akan meminta list file secara langsung ke Hugging Face Hub dan menampilkan status apakah file sudah terunduh di lokal beserta ukurannya.*

### Mengunduh Model Tertentu Secara Manual (Opsional):
```bash
python main.py --download-model face_detection/yolo-facev2m.onnx
```

---

## 4. Menjalankan API Server

Semua fungsi (identifikasi, registrasi mahasiswa, pengelolaan data wajah, model management) diakses melalui REST API.

### Database (PostgreSQL + pgvector):
Service **wajib** terhubung ke PostgreSQL dengan ekstensi pgvector; startup gagal kalau database tidak terjangkau. Skema (`src/db/schema.sql`) dibuat otomatis saat startup.

```bash
# Isi POSTGRES_PASSWORD di .env, lalu jalankan DB lokal (port 127.0.0.1:5432)
docker compose -f docker-compose.yml -f docker-compose.dev.yml up -d db
# Di .env lokal: POSTGRES_HOST=localhost
```
Koneksi diatur lewat `POSTGRES_HOST/PORT/DB/USER/PASSWORD/SSLMODE` atau `DATABASE_URL` (lihat `.env.example`).

### Konfigurasi Autentikasi (Bearer Token):
API ini menggunakan autentikasi **Bearer Token** untuk mengamankan seluruh endpoint (kecuali `/health`).

1. Buat token aman:
   ```bash
   python -c "import secrets; print(secrets.token_urlsafe(32))"
   ```
2. Set token di environment variable atau buat file `.env` dari `.env.example`:
   ```bash
   cp .env.example .env
   # Edit .env lalu atur API_TOKEN=<token_anda>
   export API_TOKEN="<token_anda>"
   ```

### Cara Menjalankan:
```bash
# Default (host 0.0.0.0, port 8000)
python main.py

# Custom host & port
python main.py --host 127.0.0.1 --port 9000

# Development mode (auto-reload)
python main.py --reload

# Atau langsung via uvicorn
uvicorn app.main:app --host 0.0.0.0 --port 8000 --reload
```

Dokumentasi interaktif Swagger UI tersedia di: `http://localhost:8000/docs` (klik tombol **Authorize** untuk memasukkan Bearer token).

### Endpoint Utama:
| Endpoint | Method | Autentikasi | Deskripsi |
|---|---|---|---|
| `/health` | GET | Bebas (Public) | Status server, model aktif, runtime, dan koneksi database |
| `/models` | GET | Bearer Token | Melihat katalog model dari Hugging Face Hub dan status download di lokal |
| `/models/download` | POST | Bearer Token | Mengunduh model tertentu dari Hugging Face ke disk server |
| `/models/switch` | POST | Bearer Token | Mengganti model deteksi atau recognizer yang sedang aktif di RAM secara instan |
| `/identify` | POST | Bearer Token | Absensi: identifikasi 1:N, mengembalikan NIM + status (`match`/`twin`/`ambiguous`/`no_match`) |
| `/register` | POST | Bearer Token | Pendaftaran wajah dari video pendek, disimpan ke database |
| `/register-image` | POST | Bearer Token | Pendaftaran wajah dari 1–6 foto (fail-fast), disimpan ke database |
| `/subjects/{nim}` | GET | Bearer Token | Info pendaftaran NIM (kembar, jumlah embedding per model), tanpa vektor |
| `/subjects/{nim}` | DELETE | Bearer Token | Hapus NIM beserta semua embedding-nya |

---

### Runtime Inferensi (OpenVINO → ONNX Runtime)

Model `.onnx` dibaca langsung oleh **OpenVINO** (tanpa konversi ke IR). Jika OpenVINO tidak terpasang atau gagal memuat model, service otomatis **fallback ke ONNX Runtime** dan mencatat peringatan di log.

| Env | Default | Keterangan |
|---|---|---|
| `INFERENCE_BACKEND` | `auto` | `auto` (OpenVINO → fallback ORT), `openvino` (wajib OpenVINO), `onnxruntime` |
| `OV_DEVICE` | `CPU` | Device OpenVINO (`CPU`, `GPU`, `AUTO`) |
| `NUM_THREADS` | `0` | Thread inferensi; `0` = otomatis. Di VPS sebaiknya = jumlah vCPU |

Hasil compile OpenVINO di-cache di `models/.cache/openvino/` sehingga startup berikutnya lebih cepat. Runtime yang aktif terlihat di `/health`:

```json
"runtime": {"face_detection": "openvino:CPU", "face_recognition": "openvino:CPU"}
```

---

## 5. Contoh Penggunaan API

Simpan token ke variabel shell untuk kemudahan:
```bash
export API_TOKEN="token-rahasia-anda"
```

### Health Check (Tanpa Token):
```bash
curl -X GET http://localhost:8000/health
```

### Absensi (Identifikasi):
```bash
curl -X POST http://localhost:8000/identify \
  -H "Authorization: Bearer $API_TOKEN" \
  -F "image=@foto.jpg"
```

### Registrasi Wajah dari Video:
```bash
curl -X POST http://localhost:8000/register \
  -H "Authorization: Bearer $API_TOKEN" \
  -F "nim=D121211001" \
  -F "video=@daftar.mp4"
```

### Registrasi Wajah dari Foto (1–6 foto):
```bash
curl -X POST http://localhost:8000/register-image \
  -H "Authorization: Bearer $API_TOKEN" \
  -F "nim=D121211001" \
  -F "images=@depan.jpg" \
  -F "images=@kiri.jpg" \
  -F "images=@kanan.jpg" \
  -F "images=@atas.jpg" \
  -F "images=@bawah.jpg" \
  -F "images=@senyum.jpg"
```

### Cek / Hapus Data Wajah NIM:
```bash
curl http://localhost:8000/subjects/D121211001 -H "Authorization: Bearer $API_TOKEN"
curl -X DELETE http://localhost:8000/subjects/D121211001 -H "Authorization: Bearer $API_TOKEN"
```

### Melihat Daftar Model:
```bash
curl -X GET http://localhost:8000/models \
  -H "Authorization: Bearer $API_TOKEN"
```
