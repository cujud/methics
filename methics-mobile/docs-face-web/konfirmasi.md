# Konfirmasi Keputusan — Absensi Wajah (methics-face)

Dokumen ini mencatat keputusan yang **sudah disepakati** dan **usulan yang masih didiskusikan** untuk alur absensi wajah. Tujuannya supaya tim methics (web service, aplikasi mahasiswa, IoT) punya pemahaman yang sama.

> Terakhir diperbarui: 30 November 2026

---

## 1. Ringkasan

| No | Topik | Keputusan | Status |
|---|---|---|---|
| 1 | Foto absensi berisi 2 wajah yang sama besar dan sama-sama di tengah | `/identify` membalas **HTTP 422** `"multiple faces"`; IoT meminta foto ulang | ✅ |
| 2 | Mahasiswa yang belum register wajah | Selalu mendapat status **`no_match`** | ✅ |
| 3 | Hasil `ambiguous` (wajah mirip 2 mahasiswa atau lebih) | Verifikasi lewat **QR Code** yang di-scan dengan aplikasi methics | 🟡 Usulan, masih didiskusikan |

---

## 2. Istilah yang dipakai

| Istilah | Arti |
|---|---|
| **methics-face** | Service pengenal wajah (repo ini). Hanya menyimpan NIM + data wajah, tidak menyimpan data absensi. |
| **Web service methics** | Backend utama methics: data mahasiswa, jadwal, dan pencatatan absensi. |
| **Aplikasi methics** | Aplikasi mahasiswa. Mahasiswa harus **login**, sehingga NIM-nya diketahui. |
| **IoT** | Perangkat absensi di kelas: ESP32-CAM + layar. |
| **Kandidat** | Daftar NIM yang wajahnya mirip dengan foto, dikirim oleh methics-face saat status `ambiguous`. |

---

## 3. Status hasil `POST /identify`

Setiap foto dari IoT dikirim web service methics ke `POST /identify`. methics-face membalas salah satu dari:

| Status | Artinya | Yang dilakukan methics |
|---|---|---|
| `match` | Wajah dikenali dengan yakin sebagai 1 NIM | Catat absensi NIM tersebut |
| `twin` | Wajah cocok dengan mahasiswa yang terdaftar kembar | Perlu verifikasi tambahan (lihat catatan di Bagian 5) |
| `ambiguous` | Wajah mirip **2 mahasiswa atau lebih** (bukan kembar), selisih skornya tipis | Verifikasi dengan QR Code (Bagian 4, usulan) |
| `no_match` | Wajah tidak cocok dengan siapa pun, atau mahasiswa belum register | Tampilkan "Wajah tidak dikenali" |
| **HTTP 422** `No face detected` | Tidak ada wajah di foto | Minta foto ulang |
| **HTTP 422** `multiple faces` | Ada 2 wajah yang sama besar di tengah, jadi tidak jelas siapa yang absen | Minta foto ulang, satu orang saja di depan kamera |

> Orang lain yang terlihat kecil atau di pinggir foto (misalnya orang lewat) **tidak** menyebabkan error. Sistem otomatis memilih wajah yang paling besar dan paling di tengah.

---

## 4. Usulan: Verifikasi QR Code saat `ambiguous`

### 4.1 Masalah yang diselesaikan

Kadang wajah seseorang mirip dengan wajah mahasiswa lain, sehingga sistem **tidak yakin** siapa yang sedang absen. Contohnya, foto si A memberi skor A = 0,62 dan B = 0,60. Kalau sistem asal memilih, bisa terjadi **salah absen** (B tercatat hadir padahal tidak).

Solusinya: sistem **tidak menebak**, tapi meminta mahasiswa membuktikan identitasnya dengan **scan QR Code memakai aplikasi methics yang sudah login**. Karena aplikasinya sudah login, NIM yang melakukan scan langsung diketahui.

### 4.2 Gambaran singkat

```
Wajah difoto ──► hasil "ambiguous" (kandidat: A, B)
                     │
                     ▼
Layar IoT menampilkan QR Code (berlaku ±60 detik, sekali pakai)
                     │
                     ▼
Mahasiswa scan QR dengan aplikasi methics (sudah login sebagai A)
                     │
                     ▼
Web service cek: QR masih berlaku? A termasuk kandidat?
                     │
           ┌─────────┴─────────┐
          Ya                 Tidak
           │                   │
   Absensi A dicatat     Ditolak, absen ulang
```

### 4.3 Langkah demi langkah

**Langkah 1. Mahasiswa berdiri di depan IoT**
ESP32-CAM mengambil foto lalu mengirimnya ke web service methics.

**Langkah 2. Web service meminta identifikasi**
Web service mengirim foto ke `POST /identify` di methics-face.

**Langkah 3. methics-face membalas `ambiguous`**
Contoh balasan:
```json
{
  "status": "ambiguous",
  "nim": null,
  "candidates": [
    {"nim": "D121211001", "similarity": 0.62},
    {"nim": "D121211045", "similarity": 0.60}
  ],
  "needs_secondary_verification": false
}
```
Artinya wajah ini mirip dua mahasiswa, dan sistem tidak berani memilih salah satunya.

**Langkah 4. Web service membuat "sesi verifikasi"**
Web service menyimpan data sementara:
- **token acak** yang sulit ditebak (bukan NIM, bukan angka urut),
- daftar **NIM kandidat** (`D121211001`, `D121211045`),
- **perangkat IoT** dan **jadwal/kelas** yang sedang berlangsung,
- **waktu kedaluwarsa**, misalnya 60 detik dari sekarang,
- status: `menunggu`.

**Langkah 5. Layar IoT menampilkan QR Code**
QR berisi token tadi, misalnya `methics://verify?token=8f3k...`. Layar juga menampilkan pesan:
> "Wajah belum dapat dipastikan. Silakan scan QR ini dengan aplikasi methics." + hitung mundur 60 detik.

**Langkah 6. Mahasiswa scan QR dengan aplikasi methics**
Mahasiswa membuka aplikasi methics (**sudah login**) lalu memilih menu scan. Aplikasi mengirim **token dari QR** + **identitas login** (misalnya JWT/session) ke web service.

**Langkah 7. Web service memeriksa**
Semua syarat berikut harus terpenuhi:
1. Token **ada** dan statusnya masih `menunggu` (belum pernah dipakai).
2. Token **belum kedaluwarsa**.
3. NIM yang login **termasuk daftar kandidat**. Ini penting: orang yang wajahnya tidak mirip sama sekali tidak bisa memakai QR ini.

**Langkah 8a. Kalau lolos**
- Absensi NIM tersebut dicatat, dengan metode `wajah + QR`.
- Token langsung **dinonaktifkan** (sekali pakai).
- Layar IoT menampilkan "Absensi berhasil: D121211001", dan aplikasi juga menampilkan konfirmasi.

**Langkah 8b. Kalau gagal**

| Kasus | Yang terjadi |
|---|---|
| QR sudah kedaluwarsa | Aplikasi: "QR kedaluwarsa, silakan absen ulang." IoT kembali ke mode kamera. |
| QR sudah dipakai | Aplikasi: "QR sudah digunakan." |
| NIM yang scan bukan kandidat | Aplikasi: "Anda tidak dapat memverifikasi absensi ini." Tidak ada yang dicatat. |
| Tidak ada yang scan sampai waktu habis | IoT kembali ke mode kamera; mahasiswa absen ulang. |

### 4.4 Diagram urutan

```mermaid
sequenceDiagram
    actor M as Mahasiswa
    participant IoT as IoT (ESP32-CAM + layar)
    participant WS as Web service methics
    participant MF as methics-face
    participant App as Aplikasi methics (login)

    M->>IoT: Berdiri di depan kamera
    IoT->>WS: Kirim foto
    WS->>MF: POST /identify (foto)
    MF-->>WS: status=ambiguous, candidates=[A, B]
    WS->>WS: Buat sesi verifikasi (token, kandidat, kedaluwarsa 60 dtk)
    WS-->>IoT: Tampilkan QR (berisi token)
    M->>App: Scan QR
    App->>WS: token + identitas login (NIM A)
    WS->>WS: Cek token berlaku & A ∈ kandidat
    alt Lolos
        WS->>WS: Catat absensi A, nonaktifkan token
        WS-->>App: "Absensi berhasil"
        WS-->>IoT: "Absensi berhasil: A"
    else Gagal
        WS-->>App: Pesan error (kedaluwarsa / bukan kandidat / sudah dipakai)
    end
```

### 4.5 Keamanan: kenapa dibuat seperti ini

| Risiko | Pencegahan |
|---|---|
| Teman memotret QR lalu mengirimkannya ke orang yang tidak hadir | Masa berlaku QR singkat (±60 detik), QR sekali pakai, dan **hanya NIM kandidat** yang bisa memakainya |
| Orang lain menebak token | Token acak dan panjang (misalnya 128-bit), bukan NIM atau nomor urut |
| QR dipakai dua kali | Token langsung dinonaktifkan setelah berhasil |
| QR dari kelas lain dipakai di kelas ini | Token terikat ke perangkat IoT dan jadwal yang sedang berlangsung |

Opsional, kalau ingin lebih ketat: aplikasi juga mengirim lokasi (GPS) atau memastikan HP terhubung ke WiFi kampus.

### 4.6 Pembagian tugas

| Pihak | Tugas |
|---|---|
| **methics-face** | Mengembalikan status `ambiguous` + daftar kandidat. **Tidak perlu fitur tambahan**, semua logika QR ada di luar service ini. |
| **Web service methics** | Membuat dan memvalidasi sesi verifikasi (token), mencatat absensi, mengirim status ke IoT dan aplikasi |
| **IoT** | Menampilkan QR + hitung mundur, menampilkan hasil, kembali ke mode kamera |
| **Aplikasi methics** | Wajib login, fitur scan QR, mengirim token + identitas login |

---

## 5. Hal yang masih perlu didiskusikan

1. **Disetujui atau tidak** alur QR untuk `ambiguous` (Bagian 4). Alternatifnya cukup foto ulang tanpa QR.
2. **Status `twin` (kembar)**: apakah memakai alur QR yang sama? Usulannya **ya**, karena masalahnya sama (model tidak bisa membedakan kembar identik). Kandidatnya diisi anggota grup kembar.
3. **Lama masa berlaku QR**: 60 detik cukup? Terlalu singkat merepotkan mahasiswa, terlalu lama membuka celah titip absen.
4. **Cara IoT mengetahui hasil scan**: IoT bertanya berkala ke web service (polling) atau web service mengirim notifikasi (WebSocket/MQTT)?
5. **Kalau mahasiswa tidak membawa HP atau HP mati**: apakah ada jalur cadangan, misalnya dosen mengonfirmasi manual?
