# Pemilihan Model dan Rencana Benchmark

Dokumen ini mendampingi `penjelasan.md`. Isinya: hasil pengukuran performa model di server produksi, alasan pemilihan model pengenalan wajah, dan rencana benchmark yang akan dipresentasikan saat ujian.

> Status: **hasil efisiensi (Bagian 2) + akurasi LFW R50 vs R100 (Bagian 4, 3 Desember 2026)**. Evaluasi dengan foto ESP32-CAM asli, CFP-FP, dan AgeDB-30 belum dijalankan.

---

## 1. Lingkungan Pengujian

| Komponen | Spesifikasi |
|---|---|
| Server | VPS Microsoft Azure (Ubuntu 24.04.5 LTS) |
| CPU | AMD EPYC 7763, **2 vCPU = 1 core fisik + SMT** |
| Instruksi CPU | AVX2, FMA. **Tidak ada** AVX-512, VNNI, FP16, maupun BF16 |
| RAM | 3,8 GB, tanpa swap |
| Runtime | Python 3.12.3, OpenVINO 2026.5, ONNX Runtime 1.32 |
| Deployment | systemd (`methics-face.service`) di belakang nginx (HTTPS, Cloudflare), PostgreSQL 16 + pgvector lokal |

Pola beban: **1 alat IoT**, jadi request datang satu per satu (tidak paralel). Status sistem: prototipe.

---

## 2. Hasil Pengukuran Efisiensi (30 November 2026)

Semua pengukuran berupa latensi satu kali inferensi (*batch* 1), input acak dengan bentuk statis, setelah 5 kali *warm-up*. Proses benchmark berjalan terpisah dari service produksi.

### 2.1 Model pengenalan (ArcFace, input 112×112)

| Model | Backbone | OpenVINO | ONNX Runtime | Ukuran file |
|---|---|---|---|---|
| `arcface_r50_fp16` | ResNet-50 | **130 ms** | 136–147 ms | 174 MB |
| `arcface_webface42m` | ResNet-100 (103 layer konvolusi) | **245 ms** | 255 ms | 261 MB |

Backbone kedua file sudah dicek langsung dari graf ONNX (2 Desember 2026):

| File | Layer Conv | Blok residual | Parameter | Kesimpulan |
|---|---|---|---|---|
| `arcface_r50_fp16` | 53 | 24 (3-4-14-3) | 43,6 juta | IResNet-50 |
| `arcface_webface42m` | 103 | 49 (3-13-30-3) | 65,2 juta | IResNet-100 |

Kedua model berbobot FP32, input `[batch, 3, 112, 112]`, output 512-d, dan tidak memuat node normalisasi (`Sub`/`Mul`) di awal graf, sehingga normalisasi dilakukan di kode. Struktur awal keduanya identik (`Conv → PRelu → BatchNormalization`). `norm_type: insightface` untuk R100 **sudah terbukti benar** lewat benchmark LFW (akurasi 99,83%, Bagian 4).

### 2.2 Model deteksi (`scrfd_2.5g_bnkps`)

| Ukuran input | OpenVINO | ONNX Runtime |
|---|---|---|
| 640×640 (default) | **77 ms** | 82–84 ms |
| 480×480 | **43 ms** | 47 ms |
| 320×320 | **19 ms** | 21 ms |

### 2.3 Temuan

1. **OpenVINO tetap lebih cepat (5–12%) walaupun CPU-nya AMD.** Plugin CPU OpenVINO memakai AVX2 yang tersedia di semua x86-64 modern. Fitur khusus Intel (AMX, iGPU, NPU) memang tidak terpakai.
2. **Menambah thread tidak membantu.** Dengan `PERFORMANCE_HINT=LATENCY`, OpenVINO otomatis memakai 1 thread (1 core fisik). Memaksa 2 thread dengan *hyper-threading* justru lebih lambat (130 → 137 ms). `NUM_THREADS` dibiarkan otomatis, sehingga vCPU kedua bebas untuk PostgreSQL, uvicorn, dan *decode* gambar.
3. **Batching ArcFace tidak mempercepat.** Batch 4 dan 8 tetap sekitar 125 ms per wajah.
4. **Penamaan "fp16" pada `arcface_r50_fp16` merujuk ke cara training**, yaitu *mixed precision* FP16 (konvensi penamaan InsightFace). Bobot yang disimpan tetap FP32, terlihat dari ukuran file 174 MB. Versi FP16 sungguhan hanya sekitar 85 MB.
5. **CPU ini tidak punya aritmetika FP16 maupun VNNI.** Bobot FP16 tetap dihitung sebagai FP32, dan kuantisasi INT8 diperkirakan hanya memberi keuntungan sekitar 1,2–1,5×.

### 2.4 Estimasi latensi end-to-end

| Konfigurasi | `/identify` (1 foto) | Register video (≈100 frame, 10–12 kandidat) |
|---|---|---|
| SCRFD@640 + R50 | ≈ 210 ms | ≈ 7,7 s deteksi + 1,5 s ArcFace |
| SCRFD@640 + R100 | ≈ 320 ms | ≈ 7,7 s deteksi + 3 s ArcFace |
| SCRFD@480 + R100 | ≈ 290 ms | ≈ 4,3 s deteksi + 3 s ArcFace |

*Kandidat* = frame video yang wajahnya lolos filter kualitas (ukuran, ketajaman, skor deteksi, pose) dan dipilih agar posenya beragam. Hanya kandidat yang diproses ArcFace, karena ArcFace adalah langkah termahal. Meng-embed semua 100 frame dengan R100 akan memakan waktu sekitar 25 detik.

---

## 3. Pemilihan Model Pengenalan: R50 vs R100

**Rekomendasi: ArcFace R100 (`arcface_webface42m`, dilatih pada WebFace42M + MS1MV2).**

| Pertimbangan | Keterangan |
|---|---|
| Latensi | ±320 ms per absensi. Untuk 1 alat dengan request berurutan, ini masih nyaman |
| Akurasi | Backbone lebih dalam dan data latih jauh lebih besar. Lebih tahan terhadap pose miring, pencahayaan buruk, dan wajah mirip |
| Biaya migrasi | Paling murah dilakukan **sekarang**, karena database embedding masih kosong. Embedding disimpan per `model_id`, jadi mengganti model setelah enroll berarti semua mahasiswa harus enroll ulang |
| RAM | Sekitar +100–150 MB dibanding R50, masih aman di 3,8 GB |

**Syarat sebelum dipakai:**
- ✅ `norm_type: insightface` sudah benar (LFW 99,83%, Bagian 4). Normalisasi yang salah tidak menimbulkan error, tetapi hasil pencocokannya buruk, sehingga perlu dibuktikan.
- ✅ Di LFW, R100 lebih baik dari R50 di semua metrik, terutama identifikasi 1:N (Bagian 4.3).
- ⏳ Konfirmasi dengan foto ESP32-CAM asli, karena LFW sudah jenuh dan kualitas fotonya jauh lebih baik.

### 3.1 Kembar identik

Model yang lebih akurat **tidak menyelesaikan** masalah kembar identik. Model terbaik pun umumnya memberi skor kemiripan kembar identik di atas threshold. Karena itu sistem memakai pendekatan berlapis:

1. **Register:** kemiripan tinggi dengan NIM lain menghasilkan `possible_duplicate`. Operator mengonfirmasi lewat `confirm_twin_of`, lalu kedua NIM masuk `twin_group`.
2. **Identifikasi:** hasil match yang termasuk `twin_group` **selalu** berstatus `twin` dengan `needs_secondary_verification: true`.
3. **Verifikasi kedua** (QR, dll.) dilakukan di aplikasi methics utama.

Model yang lebih akurat tetap bermanfaat untuk kembar non-identik, orang yang mirip, dan menekan *false match* secara umum. Benchmark kembar (Bagian 5.1) memberi bukti kuantitatif mengapa verifikasi kedua diperlukan.

---

## 4. Hasil Benchmark Akurasi: LFW (3 Desember 2026)

### 4.1 Metode

**Dataset:** *Labeled Faces in the Wild* (LFW), 13.233 foto dari 5.749 orang, versi asli 250×250 **tanpa alignment** (`lfw.tgz`), sehingga deteksi dan alignment ikut diuji. Unduhan: <https://ndownloader.figshare.com/files/5976018> (foto) dan <https://ndownloader.figshare.com/files/5976006> (`pairs.txt`). Situs resmi UMass sedang tidak dapat diakses; tautan di atas adalah *mirror* yang juga dipakai scikit-learn.

**Pipeline yang diuji sama persis dengan produksi:** SCRFD 2.5G@640 → pemilihan wajah utama → alignment 5 titik 112×112 → ArcFace → embedding ter-normalisasi L2. Script: `tests/benchmark/lfw.py`.

Benchmark terdiri atas dua mode:

1. **Verifikasi 1:1 (protokol resmi LFW).** 6.000 pasang foto (3.000 orang sama, 3.000 orang berbeda) dalam 10 *fold*. Skor = *cosine similarity*. Akurasi 10-fold dihitung dengan mencari threshold terbaik di 9 fold lalu mengujinya di fold sisanya. Angka ini dapat dibandingkan langsung dengan paper. Untuk 16 dari 7.701 foto yang tidak terdeteksi atau ambigu, dipakai wajah cadangan (wajah terdekat dengan pusat gambar atau crop tengah), praktik umum pada benchmark LFW.
2. **Identifikasi 1:N lewat database sungguhan.** Mode ini menguji jalur `/identify` secara utuh, kecuali bagian HTTP:
   - Orang dengan ≥ 2 foto dibagi: 90% di-*enroll* (1 foto per orang sebagai *gallery*) dan 10% dijadikan **unknown** (tidak terdaftar). Ditambah 1.000 orang yang hanya punya 1 foto sebagai unknown. *Seed* 0.
   - Gallery disimpan ke PostgreSQL + pgvector memakai `repository.replace_embeddings` (NIM `LFW00001` dst.) di **database terpisah** (`methics_face_bench`). Script menolak berjalan bila database berisi NIM selain `LFW*`.
   - Setiap probe (maksimal 5 per orang) dicocokkan dengan fungsi produksi `identify()` (`search_nearest` → `best_per_nim` → `decide`, `top_k` 20, margin 0,05). Probe tanpa wajah atau dengan wajah ambigu ditolak, sama seperti di produksi.
   - Hasil query pgvector dibandingkan dengan pencarian *exact* numpy untuk memastikan query database benar.

**Lingkungan:** laptop (OpenVINO CPU) dan VPS produksi (Bagian 1, OpenVINO CPU, dijalankan dengan `nice` di folder terpisah dari service).

### 4.2 Verifikasi 1:1

Hasil laptop dan VPS **identik** sampai digit terakhir. Artinya OpenVINO pada CPU VPS (tanpa AVX-512) menghasilkan embedding yang sama dengan laptop.

| Metrik | R50 (`arcface_r50_fp16`) | R100 (`arcface_webface42m`) |
|---|---|---|
| Akurasi 10-fold | 99,70% ± 0,23 | **99,83% ± 0,24** |
| EER | 0,33% | **0,27%** |
| AUC | 0,99914 | **0,99950** |
| TAR @ FAR = 0,1% | 99,60% | **99,70%** |
| TAR @ FAR = 1% | 99,77% | **99,80%** |
| Pada `sim_threshold` 0,45: akurasi / TAR / FAR | 98,72% / 97,43% / 0,00% | **99,10% / 98,20%** / 0,00% |
| Skor *genuine* (orang sama): rata-rata / persentil 5 | 0,689 / 0,504 | 0,689 / **0,521** |
| Skor *impostor* (orang beda): rata-rata / persentil 99 | 0,003 / 0,165 | 0,003 / **0,142** |
| Foto: ok / tanpa wajah / ambigu | 7.685 / 11 / 5 | 7.685 / 11 / 5 |

Grafik histogram skor dan kurva ROC dihasilkan otomatis di `bench/results/` (`*_hist.png`, `*_roc.png`).

### 4.3 Identifikasi 1:N (database, VPS)

Gallery 1.509 orang (1 embedding per orang; 3 orang dilewati karena foto gallery-nya tanpa wajah yang bersih). Probe: 3.519 foto orang terdaftar dan 1.542 foto orang tidak terdaftar.

| Pada `sim_threshold` 0,45 | R50 | R100 |
|---|---|---|
| *Rank-1* (abaikan threshold) | 99,52% | **99,66%** |
| Terdaftar → `match` benar | 96,87% | **97,84%** |
| Terdaftar → `match` **orang lain** | 0,11% (4) | **0,09% (3)** |
| Terdaftar → `ambiguous` | 0,06% | 0,06% |
| Terdaftar → `no_match` (FNIR) | 2,59% | **1,65%** |
| Terdaftar → ditolak (tanpa wajah / ambigu) | 0,37% | 0,37% |
| Tidak terdaftar → `no_match` (benar ditolak) | 99,61% | 99,61% |
| Tidak terdaftar → `match` (FPIR) | 0,39% (6) | 0,39% (6) |
| pgvector vs numpy: selisih top-1 | 0 (beda skor maks 3,6·10⁻⁷) | 0 (3,0·10⁻⁷) |
| Latensi query DB, rata-rata / p95 | 9,8 / 10,1 ms | 9,9 / 10,1 ms |

**Sweep threshold** (keputusan top-1 tanpa margin; "dikenali" = top-1 benar dan skor ≥ threshold):

| Threshold | R50: dikenali / unknown lolos | R100: dikenali / unknown lolos |
|---|---|---|
| 0,30 | 99,5% / 17,96% | 99,5% / 1,82% |
| 0,35 | 99,2% / 2,72% | **99,4% / 0,39%** |
| 0,40 | 98,7% / 0,71% | 99,0% / 0,39% |
| 0,45 | 97,3% / 0,39% | 98,2% / 0,39% |
| 0,50 | 95,2% / 0,39% | 96,1% / 0,39% |
| 0,55 | 91,3% / 0,32% | 91,6% / 0,32% |

### 4.4 Analisis kesalahan

- **Kasus "salah orang" sebagian besar berasal dari data LFW, bukan model.** Contoh kasus yang sama muncul di kedua model: *Sepp_Blatter* dikenali sebagai *Joseph_Blatter* (dua nama untuk orang yang sama, kesalahan label LFW yang dikenal), *Donald_Rumsfeld* → *Richard_Myers* dan *Michael_Schumacher* → *Rubens_Barrichello* (kemungkinan besar foto berdua, dan wajah utama yang terpilih adalah orang di sebelahnya). Jumlahnya tidak berkurang walaupun threshold dinaikkan sampai 0,50.
- **FPIR 0,39% (6 foto) juga kemungkinan besar label noise.** Angkanya sama persis di kedua model dan tetap di 0,39% pada threshold 0,35–0,50. Kesalahan model sungguhan akan turun ketika threshold dinaikkan. Mulai run berikutnya, laporan JSON memuat `unknown_matches_sample` untuk memeriksa nama-namanya.
- **Penolakan orang terdaftar (FNIR)** dipengaruhi gallery yang hanya 1 foto. Di produksi, `/register` video menyimpan beberapa pose per mahasiswa, sehingga FNIR seharusnya lebih rendah.

### 4.5 Kesimpulan

1. **Pipeline terbukti benar.** Akurasi R50 99,70% dan R100 99,83% sesuai angka paper. Alignment, normalisasi, dan backend OpenVINO tidak menurunkan akurasi.
2. **`norm_type: insightface` untuk R100 terkonfirmasi.** Normalisasi yang salah akan menurunkan akurasi secara drastis, bukan menghasilkan 99,83%.
3. **Database terbukti benar.** Hasil pgvector identik dengan pencarian exact, latensi sekitar 10 ms untuk 1.500 orang dengan *sequential scan*. Index HNSW belum diperlukan untuk skala kampus.
4. **R100 unggul di semua metrik akurasi.** Perbedaan paling bermakna terlihat di identifikasi: FNIR turun dari 2,59% ke 1,65%, dan FPIR R100 sudah mencapai titik terendahnya pada threshold 0,35, sedangkan R50 baru pada 0,45. Artinya **R100 memberi ruang threshold yang lebih lebar**: threshold dapat diturunkan agar lebih sedikit mahasiswa ditolak tanpa menambah orang asing yang lolos. Ini penting untuk foto ESP32 yang skornya cenderung lebih rendah. Biayanya latensi `/identify` naik dari ±210 ms ke ±320 ms (Bagian 2.4).
5. **Threshold `sim_threshold` = 0,45 tidak terlalu longgar untuk kedua model** (FAR verifikasi 0% di LFW).

**Batasan:**
- LFW sudah "jenuh": selisih akurasi verifikasi R50 vs R100 (≈ 8 pasang dari 6.000) masih di dalam simpangan antar-fold. CFP-FP / AgeDB-30 dan foto sendiri diperlukan untuk perbedaan yang lebih tegas.
- Foto LFW adalah foto berita berkualitas baik, jauh berbeda dari foto ESP32-CAM. **Threshold final tidak boleh ditetapkan dari LFW**, tetapi dari foto ESP32 asli.
- TAR @ FAR = 0,1% hanya bertumpu pada 3 pasang *impostor*, sehingga secara statistik kurang stabil.

### 4.6 Cara menjalankan

```bash
# Dataset: ekstrak lfw.tgz ke bench/lfw/lfw/ dan simpan pairs.txt di bench/lfw/ (bench/lfw/ dan bench/cache/ di-gitignore)
python -m tests.benchmark.lfw --mode verify
python -m tests.benchmark.lfw --mode verify --rec-model face_recognition/arcface_webface42m.onnx
python -m tests.benchmark.lfw --mode verify --backend onnxruntime
python -m tests.benchmark.lfw --mode all --db-url postgresql://USER:PASS@127.0.0.1:5432/methics_face_bench
```

- Embedding di-*cache* per kombinasi detektor + recognizer + backend di `bench/cache/`, jadi menjalankan ulang atau berganti mode menjadi cepat. Laporan JSON dan grafik tersimpan di `bench/results/`.
- Mode `identify` **wajib** memakai database terpisah. Baris `LFW*` dihapus otomatis setelah selesai (kecuali `--keep-db`).
- Waktu proses: laptop ±55 ms per foto. Di VPS, R50 ±27 menit untuk verifikasi, R100 kira-kira 2× lebih lama.
- **Di VPS:** jalankan dari folder terpisah (mis. `~/methics-face-bench`). Jangan me-*symlink* seluruh folder `models`, karena cache OpenVINO milik service (root) tidak bisa ditulis sehingga OpenVINO jatuh ke ONNX Runtime. Buat folder `models/` sendiri yang hanya me-*symlink* `face_detection/` dan `face_recognition/`, lalu jalankan dengan `MODELS_DIR=models`. Ambil kredensial DB dari `.env` produksi (`set -a; . /opt/methics-face/.env; set +a`), jangan ditulis langsung di perintah.

---

## 5. Rencana Benchmark untuk Ujian

Benchmark disusun dalam **dua sumbu**, karena pemilihan model pada dasarnya adalah *trade-off* antara akurasi dan biaya komputasi.

### 5.1 Sumbu akurasi

1. **Dataset verifikasi standar:** LFW, CFP-FP (frontal vs profil), AgeDB-30 (beda usia).
   - Metrik: akurasi verifikasi, kurva ROC, **TAR@FAR = 1e-3**.
   - Hasilnya bisa dibandingkan langsung dengan angka di paper.
2. **Data sendiri** (foto teman sekelas, diambil dengan kamera alat IoT asli):
   - histogram skor *genuine* (orang sama) vs *impostor* (orang berbeda), dan **EER**;
   - **akurasi identifikasi 1:N (rank-1)**, sesuai cara kerja `/identify`;
   - **kasus kembar:** posisi skor kembaran terhadap threshold.

### 5.2 Sumbu efisiensi (di VPS produksi)

- Latensi per wajah (mean dan p95), ukuran file, penggunaan RAM.
- OpenVINO vs ONNX Runtime (hasil awal sudah ada di Bagian 2).
- Latensi end-to-end `/identify`.

### 5.3 Model pembanding

Setiap model mewakili **satu variabel**, sehingga perbedaannya bisa dijelaskan sebabnya.

| Model | Variabel yang ditunjukkan | Kebutuhan implementasi |
|---|---|---|
| MobileFaceNet (ArcFace, `w600k_mbf`) | Model **ringan** (±4 MB): berapa akurasi yang dikorbankan demi kecepatan | Format sama dengan ArcFace, cukup entri config |
| ArcFace R50 (`arcface_r50_fp16`) | **Baseline** (model saat ini) | Sudah tersedia |
| ArcFace R100 (`arcface_webface42m`) | **Backbone lebih dalam + data latih lebih besar** | Sudah tersedia |
| AdaFace IR-101 (CVPR 2022) | **Loss function berbeda**. AdaFace unggul pada gambar berkualitas rendah, relevan untuk kamera IoT | Export PyTorch → ONNX + adapter kecil (alignment 112×112 sama). Lisensi MIT |
| FaceNet *(opsional)* | Baseline **klasik** (2015), untuk menunjukkan kemajuan bidang ini | Input 160×160 dan normalisasi berbeda, adapter lebih besar |

Narasi presentasi:
- **MobileFaceNet → R50 → R100:** pengaruh ukuran model dan data latih.
- **ArcFace vs AdaFace:** pengaruh metode training.
- **Efisiensi di VPS:** membenarkan pilihan model akhir.

**Bonus, perbandingan detektor:** SCRFD 2.5G, SCRFD 10G, YOLO-FaceV2 s, dan YOLO-FaceV2 m sudah tersedia di repo Hugging Face `AkihikoSaburo/methics`. Bandingkan latensi dan *recall*-nya, termasuk efek `input_size` 320/480/640, sebagai dasar pemilihan ukuran input SCRFD.

### 5.4 Aturan agar perbandingan adil

- Detektor, aligner, dan himpunan foto **sama** untuk semua model.
- Threshold tiap model ditentukan dengan **kriteria yang sama** (misalnya pada FAR yang sama). Jangan memakai satu angka threshold untuk semua model.
- Pengukuran efisiensi dilakukan di VPS produksi, bukan laptop.

---

## 6. Langkah Selanjutnya

1. `tests/benchmark/`:
   - ✅ `lfw.py`: verifikasi 1:1 + identifikasi 1:N lewat database (Bagian 4).
   - ⏳ evaluasi foto sendiri (folder `foto/<nama>/*.jpg` dari ESP32-CAM): histogram, EER, rank-1, kasus kembar;
   - ⏳ CFP-FP / AgeDB-30 (dataset yang belum jenuh, agar selisih model lebih tegas);
   - ⏳ script efisiensi (latensi, RAM, runtime).
2. ✅ R50 vs R100 di LFW (R100 unggul). ⏳ Konfirmasi dengan foto ESP32 → tetapkan model final → switch service (semua mahasiswa enroll ulang) → kalibrasi `sim_threshold`, `IDENTIFY_MARGIN`, `DUPLICATE_THRESHOLD`.
3. Tambahkan MobileFaceNet dan AdaFace untuk kelengkapan benchmark ujian.

**Belum diputuskan / perlu data:**
- Apakah sudah ada kumpulan foto teman sekelas dan pasangan kembar, atau perlu diambil?
- Ukuran input SCRFD final (640 / 480 / 320). Perubahan `models_config.json` menunggu persetujuan.
