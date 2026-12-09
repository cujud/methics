# Panduan Integrasi methics-face untuk Web Service

Dokumen ini ditujukan untuk **Divisi Software Engineering (Web Service)**. Isinya cara memanggil methics-face untuk **mendaftarkan wajah** dan **absensi wajah**.

> Terakhir diperbarui: 2 Desember 2026 (tambah `/subjects/{nim}` dan field `database` di `/health`). Keputusan alur (QR, kembar, dll.) ada di [`konfirmasi.md`](konfirmasi.md).

---

## 1. Gambaran singkat

methics-face adalah service terpisah yang **hanya menyimpan NIM + data wajah**. Data mahasiswa, jadwal, dan catatan absensi tetap ada di web service methics.

```
            Pendaftaran (operator)                         Absensi
 Kamera ──► Web service ──► POST /register        ESP32-CAM ──► Web service ──► POST /identify
                            POST /register-image                                   │
                                   │                                               ▼
                                   ▼                                 { status, nim, ... }
                       methics-face menyimpan wajah                  web service mencatat absensi

 Admin ──► Web service ──► GET / DELETE /subjects/{nim}   (cek status daftar wajah / hapus)
```

**Yang berubah dari versi lama:**

| Dulu | Sekarang |
|---|---|
| `POST /embed` mengembalikan vektor 512 angka, pencocokan dilakukan di web service | **Dihapus.** Pakai `POST /identify`, yang langsung mengembalikan **NIM** |
| `POST /register` (1–6 foto, `student_id`) mengembalikan vektor, tidak disimpan | `POST /register` sekarang **video**; foto pindah ke `POST /register-image`. Keduanya **menyimpan** wajah di methics-face |
| Web service menyimpan vektor wajah | **Tidak perlu lagi.** Vektor tidak pernah dikirim keluar methics-face |

---

## 2. Koneksi dan autentikasi

| | |
|---|---|
| Base URL | `https://api.algorithmics.web.id` |
| Autentikasi | Header `Authorization: Bearer <API_TOKEN>` di semua endpoint kecuali `/health` |
| Format request | `multipart/form-data` (upload file + field teks) |
| Format response | JSON |
| Dokumentasi interaktif | `https://api.algorithmics.web.id/docs` (Swagger) |

- `API_TOKEN` didapat dari divisi Sistem Cerdas. **Jangan** simpan token di aplikasi mobile atau di firmware IoT; panggil methics-face **hanya dari server web service**.
- Token salah atau tidak dikirim akan menghasilkan `401 Invalid or missing API token`.

**Timeout yang disarankan di sisi web service:**

| Endpoint | Waktu proses normal | Timeout klien |
|---|---|---|
| `/identify` | ±0,2–0,4 detik | 10 detik |
| `/register-image` | ±1–2 detik | 30 detik |
| `/register` (video) | ±5–15 detik (tergantung durasi video) | 60 detik |

---

## 3. Format NIM

Field `nim` dan `confirm_twin_of`: 1–20 karakter, hanya huruf, angka, titik, garis bawah, atau strip (`^[A-Za-z0-9._-]{1,20}$`). Contoh: `D121211001`. Format lain ditolak dengan `422`.

---

## 4. Absensi: `POST /identify`

Mengirim **1 foto** dari ESP32-CAM, lalu methics-face mencari pemilik wajah di database-nya.

### Request

| Field | Tipe | Wajib | Keterangan |
|---|---|---|---|
| `image` | file (JPEG/PNG) | ya | Foto absensi |
| `conf_threshold` | angka 0–1 | tidak | Ambang deteksi wajah. **Biarkan kosong** (pakai default server) |

```bash
curl -X POST https://api.algorithmics.web.id/identify \
  -H "Authorization: Bearer $API_TOKEN" \
  -F "image=@absen.jpg"
```

### Response (HTTP 200)

```json
{
  "status": "match",
  "nim": "D121211001",
  "similarity": 0.71,
  "candidates": [],
  "needs_secondary_verification": false,
  "confidence": 0.87,
  "model_id": "face_recognition/arcface_r50_fp16.onnx",
  "processing_time_ms": 212.4
}
```

| Field | Arti |
|---|---|
| `status` | Hasil identifikasi, lihat tabel di bawah |
| `nim` | NIM yang dikenali (`match`/`twin`), selain itu `null` |
| `similarity` | Skor kemiripan terbaik (0–1, makin besar makin mirip). Tetap diisi pada `no_match`, berguna untuk log/kalibrasi |
| `candidates` | Daftar `{nim, similarity}` untuk `twin` dan `ambiguous`; `[]` untuk status lain |
| `needs_secondary_verification` | `true` kalau perlu verifikasi tambahan (status `twin`) |
| `confidence` | Keyakinan detektor bahwa itu wajah (bukan kemiripan) |
| `model_id` | Model pengenal wajah yang dipakai |
| `processing_time_ms` | Lama proses di server |

### Apa yang harus dilakukan web service untuk setiap status

| Status | Artinya | Tindakan web service |
|---|---|---|
| `match` | Wajah dikenali dengan yakin | **Catat absensi** untuk `nim` |
| `twin` | Wajah cocok dengan mahasiswa yang terdaftar **kembar**. `nim` = skor tertinggi, `candidates` = semua anggota grup kembar | **Jangan langsung catat.** Minta verifikasi tambahan (usulan: QR Code, lihat `konfirmasi.md`) |
| `ambiguous` | Wajah mirip **2 mahasiswa atau lebih** dengan skor berdekatan. `nim` = `null`, `candidates` = NIM-NIM tersebut | **Jangan catat.** Minta foto ulang atau verifikasi QR (masih didiskusikan, lihat `konfirmasi.md`) |
| `no_match` | Tidak dikenali, atau mahasiswa **belum mendaftar wajah** | Tampilkan "Wajah tidak dikenali" |

Contoh `twin`:
```json
{
  "status": "twin",
  "nim": "D121211001",
  "similarity": 0.74,
  "candidates": [
    {"nim": "D121211001", "similarity": 0.74},
    {"nim": "D121211002", "similarity": 0.72}
  ],
  "needs_secondary_verification": true
}
```
> Pada `twin`, `similarity` anggota grup bisa `null` kalau wajahnya tidak termasuk hasil terdekat. Tetap anggap ia sebagai kandidat.

Contoh `ambiguous`:
```json
{
  "status": "ambiguous",
  "nim": null,
  "similarity": 0.62,
  "candidates": [
    {"nim": "D121211001", "similarity": 0.62},
    {"nim": "D121211045", "similarity": 0.60}
  ],
  "needs_secondary_verification": false
}
```

### Error

| HTTP | `detail` | Penyebab | Tindakan |
|---|---|---|---|
| 400 | `Empty image file received.` / `Cannot decode image...` | File kosong atau bukan gambar | Periksa upload dari IoT |
| 401 | `Invalid or missing API token` | Token salah | Periksa konfigurasi |
| 422 | `No face detected` | Tidak ada wajah di foto | Minta foto ulang |
| 422 | `multiple faces` | Ada 2 wajah yang sama besar di tengah, tidak jelas siapa yang absen | Minta foto ulang, **satu orang saja** di depan kamera |
| 503 | `Face Recognition models are not initialized.` | Server baru menyala | Coba lagi beberapa detik kemudian |

> Orang lain yang terlihat **kecil atau di pinggir** foto tidak menyebabkan error; sistem otomatis memakai wajah yang paling besar dan paling di tengah.

---

## 5. Pendaftaran wajah dengan video: `POST /register`

Cara pendaftaran yang **disarankan**. Operator merekam video pendek wajah mahasiswa.

### Request

| Field | Tipe | Wajib | Keterangan |
|---|---|---|---|
| `nim` | teks | ya | NIM mahasiswa |
| `video` | file (mp4/webm/mov/avi) | ya | Maks. **50 MB**; hanya **20 detik pertama** yang diproses |
| `confirm_twin_of` | teks | tidak | Diisi hanya setelah mendapat `possible_duplicate` dan operator memastikan mahasiswa ini **kembar** dari NIM tersebut |
| `conf_threshold` | angka 0–1 | tidak | Biarkan kosong |

```bash
curl -X POST https://api.algorithmics.web.id/register \
  -H "Authorization: Bearer $API_TOKEN" \
  -F "nim=D121211001" \
  -F "video=@daftar.mp4"
```

**Panduan merekam (tampilkan ke operator):**
1. Hanya **satu orang** di tengah layar; orang lain boleh terlihat kecil di belakang.
2. Durasi **5–15 detik**. Mahasiswa menghadap kamera, lalu **perlahan** menoleh ke kiri, kanan, sedikit ke atas, dan sedikit ke bawah.
3. Cahaya cukup, wajah tidak tertutup (masker, topi menutupi mata).
4. Kamera boleh HP/webcam. methics-face otomatis **memperkecil video ke resolusi ESP32-CAM** (640×480) supaya mirip foto absensi, jadi tidak perlu merekam 4K; **720p atau 1080p sudah cukup** dan upload lebih cepat. Usahakan **jarak wajah ke kamera mirip saat absensi**.
   - Karena diperkecil, wajah yang terlalu jauh bisa jadi terlalu kecil (`low_quality`). Wajah sebaiknya mengisi **minimal ±1/4 tinggi layar**.
5. Wajah harus terlihat **sejak 2 detik pertama**; kalau belum ada wajah sampai detik ke-2, pendaftaran langsung dihentikan.

### Response (HTTP 200)

```json
{
  "status": "registered",
  "nim": "D121211001",
  "model_id": "face_recognition/arcface_r50_fp16.onnx",
  "reason": null,
  "detail": null,
  "num_embeddings": 8,
  "similar_subjects": [],
  "image_issues": [],
  "video": {
    "frames_sampled": 50,
    "frames_with_face": 48,
    "frames_ambiguous": 0,
    "frames_low_quality": 6,
    "frames_candidate": 42,
    "frames_embedded": 16,
    "frames_rejected_identity": 0,
    "frames_used": 8,
    "stopped_early": false
  },
  "processing_time_ms": 7421.9
}
```

Field `video` berisi jumlah frame di setiap tahap. Field ini berguna untuk menjelaskan ke operator kenapa pendaftaran gagal, dan bisa diabaikan kalau tidak diperlukan.

### Status pendaftaran (berlaku juga untuk `/register-image`)

| `status` | Artinya | Tindakan web service |
|---|---|---|
| `registered` | Berhasil disimpan. Pendaftaran ulang NIM yang sama **mengganti** data wajah lama | Tandai mahasiswa "wajah terdaftar" |
| `possible_duplicate` | Wajah ini **mirip NIM lain** yang sudah terdaftar (`similar_subjects`). **Belum disimpan** | Tampilkan ke operator. Kalau memang orang **berbeda tapi kembar**, kirim ulang dengan `confirm_twin_of=<NIM kembarannya>`. Kalau ternyata orang yang sama terdaftar dengan NIM lain, periksa datanya |
| `failed` | Gagal, **tidak ada yang disimpan**. Lihat `reason` dan `detail` | Tampilkan pesan ke operator dan minta rekam ulang |

Contoh `possible_duplicate`:
```json
{
  "status": "possible_duplicate",
  "nim": "D121211002",
  "reason": "possible_duplicate",
  "detail": "face is similar to other enrolled NIM(s); if they are twins, resend with confirm_twin_of=<NIM>",
  "similar_subjects": [{"nim": "D121211001", "similarity": 0.83}],
  "num_embeddings": 0
}
```

**Nilai `reason` saat `failed`, dan pesan yang disarankan untuk operator:**

| `reason` | Penyebab | Pesan untuk operator |
|---|---|---|
| `no_face` | Tidak ada wajah di awal video, atau terlalu sedikit frame berwajah | "Wajah tidak terlihat. Pastikan wajah di tengah kamera sejak awal." |
| `ambiguous_face` | Sebagian besar frame berisi 2 wajah yang sama menonjol | "Hanya satu orang di depan kamera." |
| `low_quality` | Wajah terlalu kecil, buram, atau terlalu miring | "Dekatkan wajah, pastikan cahaya cukup, gerakkan kepala perlahan." |
| `inconsistent_identity` | Wajah di video tidak konsisten satu orang | "Rekam ulang, pastikan orang yang sama sepanjang video." |
| `twin_not_found` | NIM di `confirm_twin_of` belum terdaftar | "NIM kembaran belum terdaftar. Daftarkan dia dulu." |

### Error

| HTTP | Penyebab |
|---|---|
| 400 | Video rusak/tidak bisa dibaca, atau `confirm_twin_of` sama dengan `nim` |
| 413 | Video lebih dari 50 MB |
| 422 | Format `nim` salah atau field wajib tidak dikirim |

> ⚠️ **Sementara:** proxy server saat ini masih membatasi upload ±10 MB. Sampai batas itu dinaikkan, kirim video **di bawah 10 MB** (misalnya 720p, ±10 detik).

---

## 6. Pendaftaran wajah dengan foto: `POST /register-image`

Alternatif kalau video tidak memungkinkan (misalnya kamera hanya bisa mengirim foto).

### Request

| Field | Tipe | Wajib | Keterangan |
|---|---|---|---|
| `nim` | teks | ya | NIM mahasiswa |
| `images` | file (JPEG/PNG), **1–6 file** | ya | Kirim field `images` berulang untuk banyak foto |
| `confirm_twin_of` | teks | tidak | Sama seperti di `/register` |
| `conf_threshold` | angka 0–1 | tidak | Biarkan kosong |

Pose yang disarankan: depan, menoleh kiri (±30°), menoleh kanan (±30°), sedikit mendongak, sedikit menunduk, tersenyum. Foto juga otomatis diperkecil ke resolusi ESP32-CAM, sama seperti video.

```bash
curl -X POST https://api.algorithmics.web.id/register-image \
  -H "Authorization: Bearer $API_TOKEN" \
  -F "nim=D121211001" \
  -F "images=@depan.jpg" \
  -F "images=@kiri.jpg" \
  -F "images=@kanan.jpg"
```

**Aturannya ketat (semua atau tidak sama sekali):** kalau **satu saja** foto bermasalah (tidak ada wajah, 2 wajah sama menonjol, buram, terlalu kecil), seluruh pendaftaran `failed` dan **tidak ada yang disimpan**. Foto yang bermasalah disebutkan di `image_issues`:

```json
{
  "status": "failed",
  "nim": "D121211001",
  "reason": "no_face",
  "detail": "rejected image(s): #2",
  "image_issues": [
    {"index": 2, "filename": "kiri.jpg", "reason": "no_face", "detail": "no face detected"}
  ]
}
```
`index` dimulai dari 1, sesuai urutan upload. `reason` per foto: `no_face`, `ambiguous_face`, `low_quality`, `inconsistent_identity`.

Status (`registered` / `possible_duplicate` / `failed`) dan error sama seperti `/register`; tambahan: lebih dari 6 foto → `400`.

---

## 7. Melihat dan menghapus data wajah: `/subjects/{nim}`

### `GET /subjects/{nim}`: apakah NIM ini sudah daftar wajah?

```bash
curl https://api.algorithmics.web.id/subjects/D121211001 \
  -H "Authorization: Bearer $API_TOKEN"
```

```json
{
  "nim": "D121211001",
  "twin_nims": [],
  "embeddings": {"face_recognition/arcface_r50_fp16.onnx": 8},
  "active_model_id": "face_recognition/arcface_r50_fp16.onnx",
  "enrolled_for_active_model": true,
  "enrolled_at": "2026-12-02T10:15:00Z",
  "updated_at": "2026-12-02T10:15:00Z"
}
```

| Field | Arti |
|---|---|
| `twin_nims` | NIM lain yang tercatat sebagai kembarannya |
| `embeddings` | Jumlah data wajah yang tersimpan per model pengenal |
| `enrolled_for_active_model` | **Yang paling penting.** `false` artinya NIM ini **tidak akan dikenali** oleh `/identify` (misalnya karena model pengenal sudah diganti), jadi mahasiswa harus **daftar ulang** |

NIM yang belum pernah daftar → `404 Subject not found`. Vektor wajah tidak pernah dikirim.

### `DELETE /subjects/{nim}`: hapus data wajah

Menghapus NIM beserta **semua** data wajahnya. Dipakai misalnya kalau mahasiswa keluar, atau salah daftar NIM. Setelah dihapus, NIM itu mendapat `no_match` di `/identify` sampai daftar lagi.

```bash
curl -X DELETE https://api.algorithmics.web.id/subjects/D121211001 \
  -H "Authorization: Bearer $API_TOKEN"
```

```json
{"nim": "D121211001", "deleted": true, "twin_group_dissolved": []}
```

Kalau yang dihapus salah satu dari pasangan kembar, kembarannya otomatis **tidak lagi** dianggap kembar (tidak akan dapat status `twin` lagi). NIM kembaran itu muncul di `twin_group_dissolved`. NIM yang tidak terdaftar → `404`.

> Hanya untuk admin/operator. Endpoint ini tidak meminta konfirmasi, jadi pastikan web service menampilkan konfirmasi sebelum memanggilnya.

---

## 8. Cek status server: `GET /health`

Tanpa token. Dipakai untuk memastikan server siap.

```json
{
  "status": "ok",
  "uptime_seconds": 3621.5,
  "model_loaded": true,
  "det_model": "...",
  "rec_model": "...",
  "runtime": {"face_detection": "openvino:CPU", "face_recognition": "openvino:CPU"},
  "database": "ok"
}
```
- `status: "initializing"` berarti model masih dimuat; coba lagi sebentar.
- `database: "unreachable"` berarti database methics-face bermasalah. `/identify` dan pendaftaran akan gagal (HTTP 500) sampai database pulih. Laporkan ke divisi Sistem Cerdas.

---

## 9. Contoh kode (Node.js, `fetch` bawaan Node 18+)

```js
import { readFile } from "node:fs/promises";

const BASE = "https://api.algorithmics.web.id";
const headers = { Authorization: `Bearer ${process.env.METHICS_FACE_TOKEN}` };

// Absensi
async function identify(jpegBuffer) {
  const form = new FormData();
  form.append("image", new Blob([jpegBuffer], { type: "image/jpeg" }), "absen.jpg");
  const res = await fetch(`${BASE}/identify`, {
    method: "POST", headers, body: form, signal: AbortSignal.timeout(10_000),
  });
  if (res.status === 422) return { error: (await res.json()).detail }; // "No face detected" / "multiple faces"
  if (!res.ok) throw new Error(`methics-face ${res.status}: ${await res.text()}`);
  return res.json(); // { status, nim, candidates, ... }
}

// Pendaftaran dengan video
async function registerVideo(nim, videoPath, confirmTwinOf) {
  const form = new FormData();
  form.append("nim", nim);
  form.append("video", new Blob([await readFile(videoPath)], { type: "video/mp4" }), "daftar.mp4");
  if (confirmTwinOf) form.append("confirm_twin_of", confirmTwinOf);
  const res = await fetch(`${BASE}/register`, {
    method: "POST", headers, body: form, signal: AbortSignal.timeout(60_000),
  });
  if (!res.ok) throw new Error(`methics-face ${res.status}: ${await res.text()}`);
  return res.json(); // { status: "registered" | "possible_duplicate" | "failed", ... }
}
```

---

## 10. Hal penting lainnya

1. **Mahasiswa yang belum mendaftar wajah** selalu mendapat `no_match` di `/identify`.
2. **Mendaftar ulang** NIM yang sama **mengganti** data wajah lamanya (tidak menumpuk).
3. **Kalau model pengenal wajah diganti** oleh divisi Sistem Cerdas, **semua mahasiswa harus mendaftar ulang**, karena data wajah model lama tidak bisa dipakai model baru. Field `model_id` di response menunjukkan model yang sedang dipakai. Cek siapa yang perlu daftar ulang lewat `GET /subjects/{nim}` (`enrolled_for_active_model: false`).
4. Untuk menampilkan status "sudah/belum daftar wajah" di aplikasi, pakai `GET /subjects/{nim}` (404 = belum daftar).
5. Angka ambang (threshold) masih akan **dikalibrasi** dengan foto ESP32-CAM asli, jadi hasil `match`/`no_match` bisa sedikit berubah setelah kalibrasi. Format API tidak berubah.
