# Build My Methics untuk Android

Panduan ini menjelaskan alur build Android yang digunakan repository ini:
Vue/Vite membangun web app ke `dist/`, Capacitor menyalin aset tersebut ke
proyek native Android, lalu Gradle membuat APK.

## Persyaratan

- Node.js dan npm.
- Android Studio dengan Android SDK Platform 35 dan Android SDK Build-Tools.
- JDK 17. Android Gradle Plugin proyek ini adalah 8.7.2.
- Koneksi internet untuk mengunduh Gradle dan dependency Android saat pertama
  kali build.

`android/gradle/wrapper/gradle-wrapper.properties` menentukan Gradle 8.11.1.
Gunakan Gradle Wrapper yang disertakan; tidak perlu memasang Gradle secara
terpisah.

## 1. Siapkan source dan konfigurasi API

Buka PowerShell di folder utama repository:

```powershell
cd "C:\Users\Fikri Sujud\Documents\Projects\methics-mobile"
npm.cmd ci
```

Aplikasi menggunakan `VITE_METHICS_WEB_ORIGIN` sebagai alamat backend. Nilai
default di `.env.example` adalah:

```env
VITE_METHICS_WEB_ORIGIN=https://dash.algorithmics.web.id
```

Jika backend berada di alamat lain, buat atau perbarui `.env.local` di folder
utama sebelum build. Untuk server selain localhost, gunakan HTTPS. Variabel
`VITE_*` masuk ke bundle aplikasi, jadi jangan menyimpan password, token
rahasia, atau kredensial server di dalamnya.

Pastikan backend dapat diakses dari perangkat Android dan konfigurasi CORS-nya
mengizinkan origin aplikasi mobile. Build tetap dapat dibuat tanpa backend
tersedia, tetapi fitur login dan data absensi memerlukan koneksi ke API.

## 2. Build aset web dan sinkronkan ke Android

Jalankan:

```powershell
npm.cmd run cap:sync
```

Perintah ini menjalankan `npm run build` (termasuk pemeriksaan tipe
TypeScript/Vue), menghasilkan aset web di `dist/`, lalu menjalankan Capacitor
Sync untuk menyalin aset dan memperbarui plugin Android.

Setiap kali source web atau konfigurasi plugin berubah, jalankan kembali
`npm.cmd run cap:sync` sebelum membuat APK.

## 3. Buat APK debug

Dari PowerShell pada folder utama repository:

```powershell
Push-Location .\android
.\gradlew.bat assembleDebug
Pop-Location
```

APK debug akan dibuat di:

```text
android\app\build\outputs\apk\debug\app-debug.apk
```

APK ini untuk pengujian, bukan distribusi publik. Untuk memasangnya di
perangkat, aktifkan USB debugging dan jalankan perintah berikut jika `adb`
tersedia di PATH:

```powershell
adb install -r .\android\app\build\outputs\apk\debug\app-debug.apk
```

Atau buka proyek di Android Studio, pilih konfigurasi `app`, lalu jalankan ke
emulator/perangkat Android yang terhubung.

## 4. Buka proyek di Android Studio

Sinkronkan aset terlebih dahulu, lalu jalankan:

```powershell
npm.cmd run android
```

Perintah tersebut membuka proyek native Android. Jika Android Studio tidak
terbuka otomatis, pilih **Open** dari Android Studio dan buka folder
`android` di repository. Tunggu Gradle Sync selesai, lalu pilih emulator atau
perangkat dan tekan **Run**.

## 5. Buat APK atau AAB release bertanda tangan

Proyek ini belum menetapkan konfigurasi signing release di Gradle. Untuk
rilis, buat build bertanda tangan melalui Android Studio:

1. Pastikan langkah sinkronisasi aset sudah selesai.
2. Buka proyek `android` di Android Studio.
3. Pilih **Build > Generate Signed Bundle / APK**.
4. Pilih **APK** untuk distribusi langsung atau **Android App Bundle** untuk
   Google Play.
5. Buat atau pilih keystore, isi kredensialnya, pilih varian `release`, lalu
   selesaikan wizard.
6. Ambil file hasil dari lokasi yang ditampilkan Android Studio (umumnya di
   bawah `android\app\release\`).

Simpan keystore dan password-nya dengan aman, di luar repository. Keystore
yang sama diperlukan untuk menandatangani update aplikasi berikutnya.
Jangan commit keystore maupun kredensial signing.

## Perintah yang tersedia

| Perintah | Kegunaan |
| --- | --- |
| `npm.cmd run build` | Pemeriksaan tipe dan build web ke `dist/` |
| `npm.cmd test` | Menjalankan test proyek |
| `npm.cmd run cap:sync` | Build web lalu sinkronisasi aset/plugin Capacitor |
| `npm.cmd run android` | Membuka proyek Android di Android Studio |

Di PowerShell pada mesin dengan execution policy yang memblokir skrip npm,
gunakan `npm.cmd` seperti pada contoh di atas. Pada Command Prompt atau
terminal lain, perintah `npm` biasa dapat digunakan.

## Troubleshooting singkat

- **SDK atau Build-Tools tidak ditemukan:** pasang Android SDK Platform 35 dan
  Build-Tools dari Android Studio **SDK Manager**, lalu pastikan konfigurasi
  Android SDK lokal sudah benar.
- **Java/JDK error:** pastikan Android Studio atau `JAVA_HOME` menunjuk ke
  JDK 17.
- **Aset aplikasi tidak berubah:** jalankan `npm.cmd run cap:sync` lagi
  sebelum build Android.
- **Login gagal di perangkat:** cek `VITE_METHICS_WEB_ORIGIN`, aksesibilitas
  backend dari perangkat, HTTPS, dan pengaturan CORS mobile pada backend.
- **Gradle gagal saat pertama kali dijalankan:** pastikan koneksi internet
  tersedia agar Wrapper dan dependency dapat diunduh.
