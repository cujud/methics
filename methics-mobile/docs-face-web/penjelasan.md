# Penjelasan Alur Sistem Face Recognition (Berbasis REST API)
Dokumen ini disusun untuk melengkapi bagian deskripsi alur fungsional pada dokumen **SRS (Software Requirements Specification)**. Dokumen ini menguraikan arsitektur sistem, alur proses komputasi, dan siklus hidup pemrosesan data ketika pengguna/klien berinteraksi melalui antarmuka REST API.

> Dokumen ini menggambarkan kondisi sistem **yang sudah diimplementasikan**. Fitur yang masih direncanakan dirangkum terpisah pada Bagian 8. Panduan pemakaian API untuk tim web service tersedia di [`web-service.md`](web-service.md), sedangkan keputusan alur yang masih didiskusikan ada di [`konfirmasi.md`](konfirmasi.md).

---

## 1. Ikhtisar Arsitektur Sistem (System Overview)

Sistem ini merupakan layanan mikro (*microservice*) biometrik berbasis **FastAPI** yang menjadi bagian dari sistem presensi **methics**. Layanan ini mengintegrasikan beberapa komponen utama:
1. **Deteksi Wajah (Face Detection):** Menggunakan arsitektur **SCRFD** (*Sample and Computation Redistribution for Face Detection*) dari InsightFace, dengan model default `scrfd_2.5g_bnkps` dan alternatif `scrfd_10g`. Selain *bounding box*, SCRFD menghasilkan **5 titik landmark wajah** (mata kiri, mata kanan, ujung hidung, sudut mulut kiri, sudut mulut kanan).
2. **Pemilihan Wajah Utama (Primary Face Selection):** Apabila sebuah citra memuat lebih dari satu wajah, sistem memilih satu wajah utama berdasarkan **ukuran dan kedekatannya ke tengah citra**, sehingga orang yang berlalu-lalang di latar belakang tidak ikut diproses.
3. **Penyelarasan Wajah (Face Alignment):** Menggunakan **transformasi kesebangunan** (*similarity transform*) berbasis 5 landmark untuk memetakan wajah ke ruang kanonikal $112 \times 112$ piksel sesuai standar ArcFace. Penyelarasan berbasis *bounding box* hanya dipakai sebagai cadangan apabila landmark tidak tersedia.
4. **Pengenalan Wajah (Face Recognition / Feature Extraction):** Menggunakan arsitektur **ArcFace (ResNet-50)** untuk mengekstraksi vektor fitur berdimensi 512 (*512-dimensional embedding vector*) yang dinormalisasi $L_2$. Model ArcFace ResNet-100 (`arcface_webface42m`) telah tersedia sebagai kandidat pengganti dan menunggu hasil *benchmark* akurasi (lihat [`benchmark-model.md`](benchmark-model.md)).
5. **Basis Data Embedding:** **PostgreSQL + pgvector** menyimpan NIM dan vektor embedding mahasiswa. Data mahasiswa lainnya (identitas, jadwal, catatan presensi) tetap dikelola oleh aplikasi methics utama. Vektor embedding **tidak pernah dikirim ke luar layanan**.
6. **Runtime Inferensi:** Model ONNX dieksekusi menggunakan **OpenVINO** sebagai runtime utama, dengan **ONNX Runtime** sebagai cadangan (*fallback*) otomatis.
7. **Model Asset Manager:** Modul pengelola model yang terintegrasi langsung dengan **Hugging Face Hub** (`AkihikoSaburo/methics`) untuk katalogisasi, pengunduhan otomatis (*auto-download*), dan pergantian model saat aplikasi berjalan (*hot-switching*).

Sistem dirancang **agnostik terhadap model**: detektor dan rekognizer diakses melalui antarmuka yang seragam (`Detector` dan `Recognizer`) serta dipilih berdasarkan atribut `architecture` pada `models_config.json`. Dengan demikian, penambahan model baru cukup dilakukan dengan menambah entri konfigurasi dan sebuah adaptor kecil.

```mermaid
graph TD
    Client[Web Service methics] -->|HTTP Request + Bearer Token| API[FastAPI Gateway]
    API -->|Routing| Endpoints{Daftar Endpoint}

    Endpoints -->|POST /identify| Ident[Identification Service]
    Endpoints -->|POST /register, POST /register-image| Enroll[Enrollment Service]
    Endpoints -->|GET /models, POST /models/download, POST /models/switch| MM[ModelManager]
    Endpoints -->|GET /health| Health[Status Sistem]
    Endpoints -->|GET, DELETE /subjects/nim| Subj[Pengelolaan Subjek]

    Ident --> Pipe[FacePipeline Orchestrator]
    Enroll --> Pipe
    Ident <-->|kNN search| DB[(PostgreSQL + pgvector)]
    Enroll -->|Simpan embedding| DB
    Subj <-->|Baca / hapus subjek| DB
    Health -.->|ping| DB

    Pipe --> Det[Detector: SCRFD]
    Pipe --> Sel[Pemilihan Wajah Utama]
    Pipe --> Align[FaceAligner 112x112]
    Pipe --> Rec[Recognizer: ArcFace]

    Det --> RT[Inference Backend]
    Rec --> RT
    RT -->|Utama| OV[OpenVINO]
    RT -->|Fallback| ORT[ONNX Runtime]

    MM <-->|Sync / Download| HF[(Hugging Face Hub)]
    MM <-->|Local Cache| LocalStorage[(Direktori /models)]
```

### 1.1. Struktur Kode

| Lapisan | Lokasi | Tanggung Jawab |
| :--- | :--- | :--- |
| **HTTP** | `app/` | Aplikasi FastAPI (`main.py`), autentikasi dan dependensi (`deps.py`), skema Pydantic (`schemas.py`), serta router per fitur (`routers/`: `system`, `models`, `identify`, `register`, `subjects`). |
| **Inferensi** | `src/inference/` | Runtime inferensi (`backend.py`), pengelola model (`model_manager.py`), adaptor detektor (`detectors/`) dan rekognizer (`recognizers/`). |
| **Pemrosesan Wajah** | `src/face/` | Geometri dan NMS (`geometry.py`), pemilihan wajah utama (`selector.py`), penilaian kualitas wajah (`quality.py`), penyelarasan (`aligner.py`), dan orkestrasi pipeline (`pipeline.py`). |
| **Pendaftaran** | `src/enrollment/` | Alur pendaftaran dari foto dan video (`service.py`) serta pembacaan video (`video_reader.py`). |
| **Identifikasi** | `src/identification/` | Pencarian 1:N dan penentuan status hasil (`service.py`). |
| **Basis Data** | `src/db/` | Skema (`schema.sql`), *connection pool* (`pool.py`), dan kueri SQL (`repository.py`). |
| **Konfigurasi** | `src/config.py`, `models_config.json` | Variabel lingkungan dan parameter spesifik setiap model. |

---

## 2. Alur Inisialisasi dan Startup Server (Lifespan Startup)

Sebelum API dapat melayani permintaan klien, sistem menjalankan mekanisme inisialisasi pada siklus hidup (*lifespan*) FastAPI:
1. **Pembacaan Konfigurasi:** Sistem membaca variabel lingkungan dan berkas `.env` (`settings`), serta berkas konfigurasi model (`models_config.json`).
2. **Pemeriksaan Token API:** Apabila `API_TOKEN` tidak dikonfigurasi, sistem mencatat peringatan dan seluruh endpoint terproteksi akan menolak permintaan (*fail-closed*).
3. **Pemeriksaan Model Lokal & Auto-Download:** `ModelManager` memastikan berkas model ONNX (deteksi dan rekognisi) tersedia di direktori lokal (`models/face_detection/` dan `models/face_recognition/`). Apabila belum tersedia, model diunduh otomatis dari Hugging Face Hub.
4. **Pembacaan Parameter Model:** Setiap model diidentifikasi dengan ID relatif (misalnya `face_recognition/arcface_r50_fp16.onnx`). ID ini dipakai untuk membaca parameter model dari `models_config.json` (ukuran input, jenis normalisasi, ambang kemiripan `sim_threshold`) dan sebagai penanda `model_id` pada basis data. Apabila sebuah model tidak memiliki entri konfigurasi, sistem memakai profil bawaan dan mencatat peringatan.
5. **Pemilihan Adaptor Model:** `FacePipeline` membaca atribut `architecture` setiap model (misalnya `scrfd` dan `insightface`) dan memilih kelas adaptor yang sesuai melalui *registry*.
6. **Pemuatan Runtime Inferensi:** Setiap model dimuat melalui fungsi `create_backend()` dengan urutan berikut:
   - **OpenVINO (utama):** Berkas `.onnx` dibaca langsung tanpa konversi ke format IR. Dimensi input yang dinamis dikunci ke ukuran statis (misalnya $1 \times 3 \times 640 \times 640$ untuk detektor dan $1 \times 3 \times 112 \times 112$ untuk rekognizer) karena eksekusi pada bentuk statis lebih cepat. Model dikompilasi dengan *hint* `LATENCY`, dan hasil kompilasi disimpan di `models/.cache/openvino/` agar proses startup berikutnya lebih cepat.
   - **Inferensi pemanasan (*warm-up*):** Satu inferensi dengan masukan nol dijalankan saat pemuatan, sehingga model yang tidak kompatibel terdeteksi saat startup, bukan pada permintaan pertama.
   - **ONNX Runtime (cadangan):** Apabila OpenVINO tidak terpasang, gagal mengompilasi, atau gagal pada tahap pemanasan, sistem beralih ke ONNX Runtime (memprioritaskan `CUDAExecutionProvider` jika GPU tersedia, atau `CPUExecutionProvider`) dan mencatat peringatan pada log.
   - Pemilihan runtime dapat dipaksa melalui variabel `INFERENCE_BACKEND` (`auto`, `openvino`, atau `onnxruntime`). Jumlah *thread* diatur melalui `NUM_THREADS`, sedangkan perangkat OpenVINO melalui `OV_DEVICE`.
7. **Alokasi Singleton:** Instance `FacePipeline` disimpan sebagai objek tunggal (*thread-safe singleton*) yang digunakan bersama oleh seluruh permintaan HTTP. Karena satu *infer request* OpenVINO tidak aman diakses beberapa *thread* sekaligus, setiap eksekusi inferensi OpenVINO dilindungi *lock*.
8. **Koneksi Basis Data:** Sistem membuat *connection pool* ke PostgreSQL dan menjalankan skema basis data secara idempoten (`CREATE ... IF NOT EXISTS`). Apabila basis data tidak dapat dijangkau, proses startup **dihentikan** (*fail-fast*) agar kesalahan konfigurasi segera terlihat.

---

## 3. Alur Inti Pemrosesan Wajah

Seluruh endpoint, kecuali `/health`, dilindungi autentikasi **Bearer Token**. Token dibandingkan dengan nilai `API_TOKEN` menggunakan perbandingan waktu-konstan (`secrets.compare_digest`) untuk mencegah serangan *timing*.

### 3.1. Deteksi, Pemilihan Wajah Utama, Penyelarasan, dan Ekstraksi Fitur

Alur ini menjadi dasar seluruh endpoint pemrosesan wajah (`/identify`, `/register`, `/register-image`).

1. **Penerimaan Berkas (Request Handling):**
   - Klien mengirimkan citra atau video melalui *multipart/form-data* beserta parameter lain.
2. **Dekoding Citra:**
   - *Byte stream* didekode menjadi matriks BGR menggunakan OpenCV (`cv2.imdecode`).
   - Jika berkas kosong atau citra tidak dapat didekode, sistem mengembalikan kode status HTTP `400 Bad Request`.
3. **Prapemrosesan Deteksi (Pre-processing SCRFD):**
   - Citra diubah ukurannya dengan teknik **Letterbox Resize** menjadi $640 \times 640$ piksel dengan mempertahankan *aspect ratio*, dan sisa ruang diberi *padding*.
   - Piksel dikonversi dari BGR ke RGB, dinormalisasi dengan standar InsightFace, lalu ditransposisi menjadi tensor `[1, 3, 640, 640]`:
     $$\text{Norm}(x) = \frac{x - 127.5}{128.0}$$
4. **Inferensi SCRFD (Detection Inference):**
   - Model menghasilkan 9 tensor keluaran untuk 3 skala *stride* (8, 16, 32): skor keyakinan, jarak *bounding box*, dan jarak 5 landmark.
   - Prediksi dengan skor di bawah ambang keyakinan (default 0,5) dibuang.
   - Jarak prediksi didekode terhadap titik pusat jangkar (*anchor center*, 2 jangkar per lokasi) menjadi *bounding box* $[x_1, y_1, x_2, y_2]$ dan koordinat 5 landmark.
   - Koordinat dikembalikan (*rescale*) ke dimensi citra asli dengan menghapus efek *padding* dan skala *letterbox*.
   - Algoritma **Non-Maximum Suppression (NMS)** dengan ambang IoU (default 0,4) mengeliminasi deteksi yang tumpang tindih.
5. **Pemilihan Wajah Utama:**
   - Setiap wajah diberi skor gabungan:
     $$\text{skor} = w \cdot \text{ukuran} + (1 - w) \cdot \text{sentralitas}$$
     dengan *ukuran* = $\sqrt{\text{luas}}$ wajah relatif terhadap wajah terbesar, *sentralitas* = 1 di tengah citra dan 0 di sudut, serta $w$ = `PRIMARY_SIZE_WEIGHT` (default 0,6). Skor keyakinan detektor **tidak** dipakai, sehingga wajah kecil di latar belakang tidak terpilih walaupun terdeteksi dengan yakin.
   - Hasil pemilihan berupa salah satu dari tiga kondisi:
     - **`ok`**: satu wajah utama terpilih.
     - **`no_face`**: tidak ada wajah yang terdeteksi.
     - **`ambiguous`**: wajah kedua berukuran hampir sama (≥ `PRIMARY_AMBIGUITY_SIZE_RATIO`, default 80%) **dan** selisih skornya tipis (< `PRIMARY_AMBIGUITY_MARGIN`, default 0,10). Artinya ada dua orang yang sama-sama menonjol, sehingga tidak jelas siapa subjeknya.
6. **Penyelarasan Wajah (Face Alignment):**
   - Modul `FaceAligner` menghitung matriks **transformasi kesebangunan** (`cv2.estimateAffinePartial2D`) yang memetakan 5 landmark ke 5 titik referensi kanonikal ArcFace, lalu menerapkannya dengan `cv2.warpAffine` ke kanvas $112 \times 112$ piksel.
   - Apabila landmark tidak tersedia, sistem menggunakan penyelarasan berbasis *bounding box* dengan margin 25% sebagai cadangan.
7. **Ekstraksi Fitur (Feature Extraction ArcFace):**
   - Citra wajah $112 \times 112$ dinormalisasi sesuai atribut `norm_type` model (standar ArcFace: $\frac{x - 127.5}{128.0}$).
   - Model ArcFace mengekstraksi vektor representasi laten berdimensi 512, lalu vektor dinormalisasi dengan norma $L_2$:
     $$\mathbf{e} = \frac{\mathbf{v}}{\|\mathbf{v}\|_2}$$
     sehingga $\|\mathbf{e}\|_2 = 1$. Akibatnya, kemiripan kosinus antara dua wajah sama dengan hasil kali titik (*inner product*) kedua vektor.

**Prinsip penting:** ekstraksi fitur ArcFace adalah tahap paling mahal. Karena itu, keputusan "tidak ada wajah", "wajah ambigu", atau "kualitas buruk" **selalu diambil sebelum ArcFace dijalankan**, dan ArcFace hanya dijalankan pada wajah utama yang lolos.

```mermaid
sequenceDiagram
    autonumber
    participant Svc as Service (identify / enrollment)
    participant Pipe as FacePipeline
    participant Det as SCRFD Detector
    participant Sel as Selector
    participant Align as FaceAligner
    participant Rec as ArcFace Recognizer
    participant RT as Inference Backend (OpenVINO / ORT)

    Svc->>Pipe: detect(img_bgr)
    Pipe->>Det: detect(img_bgr)
    Det->>RT: run(blob 1x3x640x640)
    RT-->>Det: 9 tensor (skor, bbox, landmark × 3 stride)
    Note over Det: Decode anchor -> Rescale -> NMS
    Det-->>Svc: Bounding boxes, confidence, 5 landmark
    Svc->>Sel: select_primary(boxes)
    alt no_face / ambiguous / kualitas buruk
        Sel-->>Svc: Ditolak (ArcFace tidak dijalankan)
    else ok
        Sel-->>Svc: Indeks wajah utama
        Svc->>Align: align(img_bgr, bbox, landmarks)
        Align-->>Svc: Aligned crop (112x112)
        Svc->>Rec: extract_embedding(aligned_face)
        Rec->>RT: run(blob 1x3x112x112)
        RT-->>Rec: Vektor 512-D
        Note over Rec: L2 normalization
        Rec-->>Svc: Embedding 512-D
    end
```

### 3.2. Penilaian Kualitas Wajah (Khusus Pendaftaran)

Pada pendaftaran, wajah utama dinilai kualitasnya sebelum ArcFace dijalankan (modul `src/face/quality.py`). Kualitas tidak diperiksa pada identifikasi.

| Pemeriksaan | Cara Pengukuran | Ambang Default |
| :--- | :--- | :--- |
| Ukuran wajah | Sisi terpendek *bounding box* (piksel) | ≥ `MIN_FACE_SIZE` = 80 px |
| Ketajaman | Variansi Laplacian pada potongan wajah yang diubah ke $112 \times 112$ | ≥ `BLUR_THRESHOLD` = 60 |
| Menoleh (*yaw*) | Estimasi geometris dari posisi hidung terhadap kedua mata | ≤ `ENROLL_MAX_YAW` = 45° |
| Mendongak/menunduk (*pitch*) | Estimasi geometris dari posisi hidung di antara garis mata dan mulut | ≤ `ENROLL_MAX_PITCH` = 35° |

Estimasi pose juga menghasilkan label pose (`front`, `left`, `right`, `up`, `down`) yang disimpan bersama embedding. Seluruh ambang masih bersifat usulan dan akan dikalibrasi dengan citra dari kamera ESP32-CAM.

---

## 4. Alur Fungsional API

### 4.1. Alur Identifikasi Presensi (`POST /identify`)

Endpoint ini menentukan **siapa** mahasiswa pada foto presensi (identifikasi 1:N). Foto berasal dari perangkat IoT (ESP32-CAM) dan diteruskan oleh web service methics.

1. Klien mengirimkan satu citra (`image`) beserta `conf_threshold` opsional.
2. Sistem menjalankan deteksi dan pemilihan wajah utama (Bagian 3.1):
   - Tidak ada wajah → `422 Unprocessable Entity` dengan pesan `No face detected`.
   - Wajah utama ambigu (dua wajah sama besar di tengah) → `422 Unprocessable Entity` dengan pesan `multiple faces`.
   - Pada kedua kondisi tersebut ArcFace tidak dijalankan.
3. Wajah utama diselaraskan dan diekstraksi menjadi embedding.
4. Sistem mencari `IDENTIFY_TOP_K` (default 20) embedding terdekat di basis data menggunakan operator *inner product* pgvector, **hanya untuk `model_id` rekognizer yang sedang aktif**.
5. Hasil pencarian dikelompokkan per NIM; skor setiap NIM adalah kemiripan embedding terdekat miliknya.
6. Sistem menentukan status berdasarkan ambang kemiripan model (`sim_threshold` pada `models_config.json`) dan margin (`IDENTIFY_MARGIN`, default 0,05):

| Status | Kondisi | `nim` | `candidates` | `needs_secondary_verification` |
| :--- | :--- | :--- | :--- | :--- |
| `match` | Skor NIM teratas ≥ ambang dan tidak ada NIM lain ≥ ambang dengan selisih < margin | NIM teratas | `[]` | `false` |
| `twin` | Skor NIM teratas ≥ ambang dan NIM tersebut terdaftar dalam grup kembar (selalu berlaku walaupun selisih skornya besar) | NIM teratas | Seluruh anggota grup kembar | `true` |
| `ambiguous` | Terdapat NIM lain (bukan kembar) yang juga ≥ ambang dengan selisih skor < margin | `null` | NIM-NIM dengan skor berdekatan | `false` |
| `no_match` | Skor NIM teratas < ambang, termasuk mahasiswa yang belum mendaftar | `null` | `[]` | `false` |

7. Sistem mengembalikan status, NIM, skor kemiripan terbaik (`similarity`), kandidat, penanda verifikasi tambahan, keyakinan deteksi (`confidence`), `model_id`, dan waktu pemrosesan. **Vektor embedding tidak dikembalikan.**

Verifikasi tambahan untuk status `twin` (dan usulan untuk `ambiguous`, misalnya dengan QR Code) dikerjakan oleh aplikasi methics utama, bukan oleh layanan ini (lihat `konfirmasi.md`).

```mermaid
sequenceDiagram
    autonumber
    participant IoT as IoT (ESP32-CAM)
    participant WS as Web Service methics
    participant API as methics-face (/identify)
    participant Pipe as FacePipeline
    participant DB as PostgreSQL + pgvector

    IoT->>WS: Foto presensi
    WS->>API: POST /identify (image + Bearer Token)
    API->>Pipe: process_primary_face(img)
    alt Tidak ada wajah / wajah ambigu
        Pipe-->>API: no_face / ambiguous
        API-->>WS: 422 No face detected / multiple faces
    else Wajah utama ditemukan
        Pipe-->>API: Embedding 512-D
        API->>DB: Top-K terdekat (model_id aktif)
        DB-->>API: (NIM, similarity)
        Note over API: Kelompokkan per NIM -> tentukan status
        API-->>WS: 200 {status, nim, candidates, ...}
    end
    WS->>WS: Catat presensi / minta verifikasi tambahan
```

---

### 4.2. Alur Pendaftaran Wajah dari Video (`POST /register`)

Endpoint ini mendaftarkan wajah mahasiswa dari video pendek yang direkam operator (tanpa pemeriksaan *liveness*). Dari satu video diperoleh beberapa embedding dengan pose beragam.

1. Klien mengirimkan `nim`, berkas `video`, `confirm_twin_of` opsional, dan `conf_threshold` opsional.
2. **Penyimpanan sementara:** video ditulis ke berkas sementara secara bertahap. Apabila ukurannya melebihi `VIDEO_MAX_MB` (default 50 MB), sistem mengembalikan `413`. Berkas sementara selalu dihapus setelah pemrosesan.
3. **Pemeriksaan kembar:** apabila `confirm_twin_of` diisi tetapi NIM tersebut belum terdaftar, pendaftaran gagal (`twin_not_found`) sebelum model dijalankan.
4. **Pengambilan frame:** frame diambil sekitar `VIDEO_SAMPLE_FPS` (default 5) frame per detik, hanya dari `VIDEO_MAX_SECONDS` (default 20) detik pertama. Video yang tidak dapat dibaca menghasilkan `400`.
5. **Penyamaan dengan kamera absensi:** setiap frame diperkecil ke resolusi ESP32-CAM (Bagian 4.3a) sebelum diproses lebih lanjut.
6. **Tahap deteksi (tanpa ArcFace):** pada setiap frame dilakukan deteksi, pemilihan wajah utama, dan penilaian kualitas (Bagian 3.2).
   - Frame tanpa wajah, dengan wajah ambigu, atau berkualitas buruk **dilewati** (tidak menggagalkan pendaftaran).
   - Dari frame yang lolos, hanya potongan wajah $112 \times 112$ yang disimpan di memori, bukan frame utuh, agar penggunaan RAM tetap kecil.
   - Apabila sampai detik ke-`VIDEO_NO_FACE_GRACE_SECONDS` (default 2) belum ada wajah sama sekali, pemrosesan **dihentikan lebih awal** dengan status `failed` (`no_face`).
7. **Pemeriksaan jumlah frame:** apabila frame berwajah atau frame yang lolos kurang dari `ENROLL_MIN_EMBEDDINGS` (default 3), pendaftaran gagal (`no_face`, `ambiguous_face`, atau `low_quality`) tanpa menjalankan ArcFace.
8. **Tahap ekstraksi fitur terbatas:** dari frame yang lolos dipilih paling banyak $2 \times$ `ENROLL_MAX_EMBEDDINGS` (default 16) frame dengan **pose paling beragam** (pemilihan *greedy* berdasarkan jarak *yaw*/*pitch*, dimulai dari frame frontal terbaik). Hanya frame inilah yang diproses ArcFace.
9. **Konsistensi identitas:** sistem mencari identitas dominan dalam video. Embedding yang paling mirip dengan seluruh embedding lain (*medoid*) dijadikan acuan; embedding yang tidak cukup mirip dengan rata-rata kelompok acuan (< `ENROLL_CONSISTENCY_THRESHOLD`) dibuang. Dengan cara ini, orang lain yang sempat tertangkap di beberapa frame tidak ikut tersimpan. Apabila sisa embedding kurang dari minimum, pendaftaran gagal (`inconsistent_identity`).
10. **Pemilihan akhir:** dari embedding yang konsisten dipilih paling banyak `ENROLL_MAX_EMBEDDINGS` (default 8) dengan pose paling beragam.
11. **Pemeriksaan duplikat dan penyimpanan** (Bagian 4.4).
12. Sistem mengembalikan status pendaftaran beserta statistik jumlah frame di setiap tahap (`video`).

---

### 4.3. Alur Pendaftaran Wajah dari Foto (`POST /register-image`)

Endpoint ini mendaftarkan wajah dari **1–6 foto** dengan pose berbeda. Pose yang disarankan: depan, menoleh ke kiri (±30°), menoleh ke kanan (±30°), sedikit mendongak, sedikit menunduk, dan tersenyum. Berbeda dengan video, aturan pada endpoint ini bersifat **ketat (*fail-fast*)**: seluruh foto harus lolos.

1. Klien mengirimkan `nim`, berkas `images` (1–6), `confirm_twin_of` opsional, dan `conf_threshold` opsional. Jumlah foto di luar rentang 1–6 menghasilkan `400`.
2. **Pemeriksaan kembar** sama seperti pada video.
3. **Tahap deteksi pada SELURUH foto (tanpa ArcFace):** setiap foto diperkecil ke resolusi ESP32-CAM (Bagian 4.3a), lalu melalui deteksi, pemilihan wajah utama, dan penilaian kualitas. Apabila **satu saja** foto tidak memuat wajah (`no_face`), memuat wajah ambigu (`ambiguous_face`), atau berkualitas buruk (`low_quality`), pendaftaran langsung gagal. Respons mencantumkan nomor urut, nama berkas, dan alasan setiap foto yang bermasalah (`image_issues`). Tidak ada embedding yang dihitung maupun disimpan.
4. **Tahap ekstraksi fitur:** ArcFace dijalankan pada wajah utama setiap foto.
5. **Konsistensi identitas:** setiap embedding harus cukup mirip dengan rata-rata embedding foto lainnya (≥ `ENROLL_CONSISTENCY_THRESHOLD`, default 0,35). Foto yang tampak seperti orang lain menyebabkan pendaftaran gagal (`inconsistent_identity`).
6. **Pemeriksaan duplikat dan penyimpanan** (Bagian 4.4).

### 4.3a. Penyamaan Citra Pendaftaran dengan Kamera Absensi

Kamera yang dipakai saat pendaftaran **berbeda** dengan kamera absensi. Absensi memakai ESP32-CAM yang beresolusi rendah dan berkompresi JPEG, sedangkan pendaftaran memakai kamera lain yang umumnya lebih tajam. Embedding dari citra tajam beresolusi tinggi cenderung kurang mirip dengan embedding dari foto ESP32-CAM milik orang yang sama, sehingga skor kemiripan saat absensi turun.

Karena itu, setiap frame video dan setiap foto pendaftaran **diperkecil ke resolusi ESP32-CAM sebelum tahap apa pun** (deteksi, penilaian kualitas, dan ArcFace):

- Resolusi target diatur dengan `ENROLL_CAMERA_RESOLUTION` (default `640x480`, sesuai mode VGA ESP32-CAM yang dipakai). Citra diperkecil agar muat di dalam resolusi tersebut dengan **rasio aspek tetap**, memakai interpolasi `INTER_AREA`. Contoh: video 1920×1080 menjadi 640×360.
- Untuk video potret (ponsel tegak), kotak target otomatis diputar (480×640).
- Citra yang sudah lebih kecil dari target **tidak diperbesar**.
- Opsional, `ENROLL_JPEG_QUALITY` (1–100) mengompresi ulang citra sebagai JPEG untuk meniru artefak kompresi ESP32-CAM. Default `0` (mati).

Konsekuensinya, ambang kualitas (`MIN_FACE_SIZE`, `BLUR_THRESHOLD`) dinilai pada citra yang sudah diperkecil, sama seperti kondisi saat absensi. `/identify` tidak diubah karena fotonya memang berasal dari ESP32-CAM.

---

### 4.4. Pemeriksaan Duplikat, Mahasiswa Kembar, dan Penyimpanan

Tahap akhir ini sama untuk pendaftaran dari video maupun foto.

1. **Pemeriksaan duplikat:** setiap embedding baru dicari kemiripannya terhadap embedding NIM lain di basis data. NIM yang sedang didaftarkan beserta grup kembarnya (dan grup kembar `confirm_twin_of`, bila ada) dikecualikan. Apabila ada NIM lain dengan kemiripan ≥ `DUPLICATE_THRESHOLD` (default 0,50), pendaftaran **ditahan** dengan status `possible_duplicate` dan daftar NIM yang mirip (`similar_subjects`). Tidak ada data yang disimpan.
2. **Konfirmasi kembar:** apabila operator memastikan kedua mahasiswa adalah kembar, pendaftaran dikirim ulang dengan `confirm_twin_of=<NIM kembaran>`. Kedua NIM kemudian dimasukkan ke grup kembar yang sama, sehingga identifikasi selanjutnya menghasilkan status `twin`.
3. **Penyimpanan atomik:** dalam satu transaksi basis data, sistem membuat atau memperbarui data subjek (NIM), menghapus embedding lama NIM tersebut **untuk `model_id` yang sama**, menyimpan embedding baru beserta label pose dan nilai kualitasnya, lalu menautkan grup kembar bila diminta. Apabila salah satu langkah gagal, seluruh perubahan dibatalkan.

| Status Pendaftaran | Arti |
| :--- | :--- |
| `registered` | Berhasil; `num_embeddings` menyatakan jumlah embedding yang disimpan. |
| `possible_duplicate` | Wajah mirip NIM lain; belum disimpan. |
| `failed` | Gagal; alasan pada `reason`: `no_face`, `ambiguous_face`, `low_quality`, `inconsistent_identity`, atau `twin_not_found`. |

Status `possible_duplicate` dan `failed` dikembalikan dengan kode HTTP `200`, karena permintaannya valid tetapi hasil pemrosesannya tidak dapat disimpan.

---

### 4.5. Alur Manajemen dan Pergantian Model Dinamis (Model Management API)

Sistem mendukung pergantian model saat aplikasi berjalan tanpa perlu me-*restart* layanan (*hot reloading*).

#### 1. Katalogisasi Model (`GET /models`):
- Klien meminta daftar model yang terdaftar pada konfigurasi, tersedia di Hugging Face Hub, maupun yang sudah ada di direktori lokal.
- Sistem mengembalikan metadata model: nama, arsitektur, parameter konfigurasi, ukuran berkas, status unduhan (`downloaded`), penanda model default (`is_default`), dan status koneksi ke Hugging Face Hub (`online`). Parameter `refresh_remote=false` dapat digunakan untuk melewati kueri ke Hugging Face.

#### 2. Pengunduhan Model Terarah (`POST /models/download`):
- Klien mengirimkan `model_id` (misalnya `"face_detection/scrfd_10g.onnx"`) dan opsi `force` untuk mengunduh ulang.
- `ModelManager` mengunduh berkas ONNX dari Hugging Face Hub ke direktori lokal `models/`.

#### 3. Pergantian Model Aktif (`POST /models/switch`):
- Klien mengirimkan model deteksi dan/atau rekognisi baru, beserta ambang keyakinan dan IoU opsional.
- Sistem memastikan berkas model tersedia (diunduh bila perlu), lalu membangun instance `FacePipeline` baru melalui `get_pipeline(force_reload=True)` di bawah *thread lock*. Runtime inferensi untuk model baru dipilih ulang dengan urutan OpenVINO → ONNX Runtime.
- Setelah selesai, instance baru menggantikan singleton. Permintaan yang sedang berjalan tetap menyelesaikan prosesnya dengan instance sebelumnya.
- Jika pemuatan gagal, sistem mengembalikan `400 Bad Request` dan pipeline lama tetap aktif.
- **Dampak terhadap data wajah:** embedding disimpan per `model_id`. Setelah rekognizer diganti, identifikasi hanya mencari embedding milik model baru, sehingga **seluruh mahasiswa harus mendaftar ulang**. Embedding model lama tetap tersimpan dan dapat dipakai kembali apabila model lama diaktifkan lagi.

```mermaid
sequenceDiagram
    autonumber
    actor Admin as Client / Admin
    participant API as FastAPI (/models/switch)
    participant Pipe as Singleton FacePipeline
    participant MM as ModelManager
    participant HF as Hugging Face Hub
    participant RT as Inference Backend

    Admin->>API: POST /models/switch {det_model: "face_detection/scrfd_10g.onnx"}
    API->>Pipe: get_pipeline(new_det, new_rec, force_reload=True)
    Note over Pipe: Thread lock
    Pipe->>MM: ensure_model("face_detection/scrfd_10g.onnx")
    alt Berkas belum ada di lokal
        MM->>HF: hf_hub_download
        HF-->>MM: Berkas ONNX tersimpan di disk
    end
    MM-->>Pipe: Jalur file lokal valid
    Pipe->>RT: create_backend() (OpenVINO, fallback ONNX Runtime)
    RT-->>Pipe: Runtime siap (setelah warm-up)
    Note over Pipe: Ganti singleton -> release lock
    Pipe-->>API: Pipeline baru aktif
    API-->>Admin: HTTP 200 OK (Model Berhasil Diganti)
```

---

### 4.6. Alur Pemantauan Kesehatan Sistem (`GET /health`)

Endpoint publik (tanpa token) ini berfungsi sebagai *readiness probe* dan *liveness probe*:
- Mengembalikan status kesiapan server (`status`: `"ok"` atau `"initializing"`) dan `model_loaded`.
- Menyajikan waktu aktif server (`uptime_seconds`).
- Menampilkan model deteksi dan rekognisi yang sedang aktif (`det_model`, `rec_model`).
- Menampilkan **runtime inferensi yang aktif** untuk setiap model (`runtime`), misalnya `{"face_detection": "openvino:CPU", "face_recognition": "openvino:CPU"}`. Nilai ini menunjukkan apakah sistem berjalan dengan OpenVINO atau sedang memakai ONNX Runtime sebagai cadangan.
- Menampilkan **status koneksi basis data** (`database`: `"ok"` atau `"unreachable"`) berdasarkan kueri sederhana `SELECT 1`. Status basis data dilaporkan terpisah dan tidak mengubah nilai `status`, yang hanya mencerminkan kesiapan model. Apabila basis data tidak merespons, jawaban `/health` tertunda paling lama `DB_CONNECT_TIMEOUT` detik.

---

### 4.7. Alur Pengelolaan Data Subjek (`GET` dan `DELETE /subjects/{nim}`)

Kedua endpoint ini dilindungi Bearer Token dan hanya bekerja dengan metadata; **vektor embedding tidak pernah dikembalikan**.

#### 1. Informasi Pendaftaran (`GET /subjects/{nim}`):
- Sistem membaca data subjek dari tabel `face_subject`, menghitung jumlah embedding per `model_id` pada tabel `face_embedding`, dan mengambil daftar NIM lain dalam grup kembar yang sama.
- Respons memuat `nim`, `twin_nims`, `embeddings` (jumlah embedding per `model_id`), `active_model_id` (rekognizer yang sedang dipakai), `enrolled_for_active_model`, `enrolled_at`, dan `updated_at`.
- `enrolled_for_active_model` bernilai `false` apabila NIM hanya memiliki embedding dari rekognizer lain. NIM tersebut tidak dapat ditemukan oleh `/identify` sampai mendaftar ulang. Informasi ini berguna setelah pergantian model (Bagian 4.5).
- NIM yang tidak terdaftar menghasilkan `404 Subject not found`.

#### 2. Penghapusan Subjek (`DELETE /subjects/{nim}`):
- Dalam satu transaksi, sistem menghapus baris `face_subject`; seluruh embedding NIM tersebut (untuk semua `model_id`) ikut terhapus melalui `ON DELETE CASCADE`.
- **Pembubaran grup kembar:** apabila subjek yang dihapus anggota grup kembar dan grup tersebut tinggal berisi kurang dari dua anggota, grup dibubarkan dan anggota yang tersisa dilepas dari grup. Tanpa langkah ini, mahasiswa yang tersisa akan selalu mendapat status `twin` pada `/identify`, padahal kembarannya sudah tidak terdaftar. NIM yang dilepas dikembalikan pada `twin_group_dissolved`.
- Respons: `{"nim": ..., "deleted": true, "twin_group_dissolved": [...]}`. NIM yang tidak terdaftar menghasilkan `404 Subject not found`.

---

## 5. Matriks Ringkasan Endpoint API

| Metode HTTP | Endpoint | Autentikasi | Deskripsi Fungsi | Parameter Input Kunci | Format Keluaran |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **GET** | `/health` | Publik | Pemeriksaan status, model aktif, runtime inferensi, dan koneksi basis data | - | `application/json` |
| **GET** | `/subjects/{nim}` | Bearer Token | Informasi pendaftaran wajah sebuah NIM (tanpa vektor) | `nim` (path) | `application/json` |
| **DELETE** | `/subjects/{nim}` | Bearer Token | Menghapus NIM beserta seluruh embedding-nya | `nim` (path) | `application/json` |
| **POST** | `/identify` | Bearer Token | Identifikasi 1:N mahasiswa pada foto presensi; mengembalikan NIM dan status | `image` (file), `conf_threshold` (form) | `application/json` |
| **POST** | `/register` | Bearer Token | Pendaftaran wajah dari video, disimpan ke basis data | `nim`, `video` (file), `confirm_twin_of`, `conf_threshold` (form) | `application/json` |
| **POST** | `/register-image` | Bearer Token | Pendaftaran wajah dari 1–6 foto (*fail-fast*), disimpan ke basis data | `nim`, `images` (file, 1–6), `confirm_twin_of`, `conf_threshold` (form) | `application/json` |
| **GET** | `/models` | Bearer Token | Menampilkan katalog model lokal & Hugging Face | `refresh_remote` (query boolean) | `application/json` |
| **POST** | `/models/download` | Bearer Token | Mengunduh bobot model dari Hugging Face Hub | `model_id`, `force` (JSON body) | `application/json` |
| **POST** | `/models/switch` | Bearer Token | Mengganti model aktif secara dinamis (*hot-switch*) | `det_model`, `rec_model`, `conf_threshold`, `iou_threshold` (JSON body) | `application/json` |

---

## 6. Konfigurasi

### 6.1. Runtime Inferensi

| Variabel Lingkungan | Nilai Default | Keterangan |
| :--- | :--- | :--- |
| `INFERENCE_BACKEND` | `auto` | `auto` (OpenVINO, lalu ONNX Runtime bila gagal), `openvino` (wajib OpenVINO, gagal jika tidak tersedia), atau `onnxruntime`. |
| `OV_DEVICE` | `CPU` | Perangkat eksekusi OpenVINO (`CPU`, `GPU`, `AUTO`). |
| `NUM_THREADS` | `0` | Jumlah *thread* inferensi; `0` berarti otomatis (disarankan). |

### 6.2. Pemilihan Wajah, Identifikasi, dan Pendaftaran

Seluruh nilai berikut masih bersifat usulan dan akan dikalibrasi dengan data asli.

| Variabel Lingkungan | Nilai Default | Keterangan |
| :--- | :--- | :--- |
| `PRIMARY_SIZE_WEIGHT` | `0.6` | Bobot ukuran wajah pada skor wajah utama (sisanya bobot sentralitas). |
| `PRIMARY_AMBIGUITY_MARGIN` | `0.10` | Selisih skor maksimum dua wajah agar dianggap ambigu. |
| `PRIMARY_AMBIGUITY_SIZE_RATIO` | `0.80` | Rasio ukuran minimum dua wajah agar dianggap ambigu. |
| `SIM_THRESHOLD` | `0.45` | Ambang kemiripan cadangan; nilai utama diambil dari `sim_threshold` model pada `models_config.json`. |
| `IDENTIFY_TOP_K` | `20` | Jumlah embedding terdekat yang dicari di basis data. |
| `IDENTIFY_MARGIN` | `0.05` | Selisih skor minimum agar hasil dianggap `match`, bukan `ambiguous`. |
| `DUPLICATE_THRESHOLD` | `0.50` | Ambang kemiripan terhadap NIM lain untuk status `possible_duplicate`. |
| `ENROLL_CONSISTENCY_THRESHOLD` | `0.35` | Kemiripan minimum antar-embedding dari orang yang sama. |
| `MIN_FACE_SIZE` | `80` | Ukuran wajah minimum (piksel) saat pendaftaran. |
| `BLUR_THRESHOLD` | `60` | Ketajaman minimum (variansi Laplacian) saat pendaftaran. |
| `ENROLL_MAX_YAW` / `ENROLL_MAX_PITCH` | `45` / `35` | Batas pose kepala (derajat) saat pendaftaran. |
| `ENROLL_CAMERA_RESOLUTION` | `640x480` | Resolusi kamera absensi (ESP32-CAM, mode VGA); citra pendaftaran diperkecil ke ukuran ini. `off` menonaktifkan. |
| `ENROLL_JPEG_QUALITY` | `0` | Kualitas re-encode JPEG (1–100) untuk meniru kompresi ESP32-CAM; `0` = mati. |
| `ENROLL_MIN_EMBEDDINGS` / `ENROLL_MAX_EMBEDDINGS` | `3` / `8` | Jumlah minimum frame layak dan jumlah embedding yang disimpan (video). |
| `VIDEO_MAX_MB` / `VIDEO_MAX_SECONDS` | `50` / `20` | Batas ukuran unggahan dan durasi video yang diproses. |
| `VIDEO_SAMPLE_FPS` | `5` | Jumlah frame yang diambil per detik. |
| `VIDEO_NO_FACE_GRACE_SECONDS` | `2` | Batas waktu munculnya wajah sebelum pendaftaran dihentikan lebih awal. |

### 6.3. Basis Data

Koneksi diatur melalui `POSTGRES_HOST`, `POSTGRES_PORT`, `POSTGRES_DB`, `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_SSLMODE` (atau `DATABASE_URL`), serta ukuran *pool* `DB_POOL_MIN_SIZE`, `DB_POOL_MAX_SIZE`, dan `DB_CONNECT_TIMEOUT`.

Skema basis data:

| Tabel | Isi |
| :--- | :--- |
| `face_subject` | NIM, grup kembar (`twin_group_id`), waktu pendaftaran dan pembaruan. |
| `face_embedding` | Banyak embedding per NIM: `model_id`, vektor `vector(512)`, label pose, nilai kualitas. |
| `twin_group` | Grup mahasiswa kembar. |

Kemiripan kosinus dihitung sebagai $-(\mathbf{a} \mathbin{<\#>} \mathbf{b})$, karena operator `<#>` pgvector menghasilkan *negative inner product* dan seluruh vektor telah dinormalisasi $L_2$.

---

## 7. Penanganan Kondisi Galat (Error Handling)

Dalam perancangan SRS, alur alternatif penanganan kondisi galat didefinisikan sebagai berikut:

| Kode HTTP | Nama Galat | Kondisi Terjadinya | Tindakan Pemulihan Sistem |
| :--- | :--- | :--- | :--- |
| **400 Bad Request** | `Empty image file` / `Cannot decode image` | Berkas citra kosong, bukan gambar valid, atau korup. | Menghentikan eksekusi sebelum inferensi dan mengembalikan pesan detail format. |
| **400 Bad Request** | `Cannot read video` | Berkas video kosong, korup, atau formatnya tidak didukung. | Berkas sementara dihapus dan permintaan ditolak. |
| **400 Bad Request** | Parameter tidak valid | `/register-image` menerima 0 atau lebih dari 6 foto, atau `confirm_twin_of` sama dengan `nim`. | Menolak permintaan sebelum pemrosesan. |
| **400 Bad Request** | `Model Switch/Download Error` | Model ID tidak ditemukan, unduhan gagal, atau model tidak dapat dimuat. | Pipeline tetap mempertahankan model lama yang sedang aktif. |
| **401 Unauthorized** | `Invalid or missing API token` | Token Bearer tidak dikirim, salah, atau `API_TOKEN` belum dikonfigurasi di server. | Menolak permintaan (*fail-closed*). |
| **404 Not Found** | `Subject not found` | NIM pada `GET`/`DELETE /subjects/{nim}` tidak terdaftar. | Tidak ada perubahan data. |
| **413 Payload Too Large** | `video exceeds ... MB` | Video melebihi `VIDEO_MAX_MB`. | Penulisan berkas sementara dihentikan dan berkas dihapus. |
| **422 Unprocessable Entity** | `No face detected` | Foto pada `/identify` tidak memuat wajah. | ArcFace tidak dijalankan; klien diminta mengambil foto ulang. |
| **422 Unprocessable Entity** | `multiple faces` | Foto pada `/identify` memuat dua wajah yang sama menonjol di tengah. | ArcFace tidak dijalankan; klien diminta mengambil foto ulang dengan satu orang. |
| **422 Unprocessable Entity** | Validasi input | Format `nim` tidak sesuai (`^[A-Za-z0-9._-]{1,20}$`) atau field wajib tidak dikirim. | Menolak permintaan sebelum pemrosesan. |
| **200 OK** (`status: failed` / `possible_duplicate`) | Pendaftaran tidak dapat disimpan | Wajah tidak ditemukan, ambigu, berkualitas buruk, tidak konsisten, mirip NIM lain, atau NIM kembar tidak terdaftar. | Tidak ada data yang disimpan; alasan dikembalikan pada `reason`, `detail`, dan `image_issues`. |
| **503 Service Unavailable** | `Models not initialized` | Permintaan masuk sebelum proses *lifespan startup* selesai memuat model. | Klien disarankan melakukan *retry* dengan strategi *exponential backoff*. |
| *(gagal startup)* | Basis data tidak terjangkau | PostgreSQL mati atau konfigurasi koneksi salah. | Layanan tidak dijalankan (*fail-fast*) hingga basis data tersedia. |
| *(log peringatan)* | `OpenVINO unavailable` | OpenVINO tidak terpasang atau gagal memuat model saat `INFERENCE_BACKEND=auto`. | Sistem otomatis beralih ke ONNX Runtime; runtime aktif terlihat pada `/health`. |

---

## 8. Rencana Pengembangan (Belum Diimplementasikan)

- Kalibrasi ambang (`sim_threshold`, `MIN_FACE_SIZE`, `BLUR_THRESHOLD`, dan lainnya) menggunakan citra ESP32-CAM asli, serta penetapan model rekognizer final (ArcFace R50 atau R100) melalui *benchmark*.
- Verifikasi tambahan melalui QR Code untuk status `ambiguous` dan `twin` pada aplikasi methics utama (masih didiskusikan; lihat `konfirmasi.md`).
