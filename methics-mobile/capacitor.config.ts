import type { CapacitorConfig } from '@capacitor/cli'

const config: CapacitorConfig = {
  appId: 'algorithmics.web.id',
  appName: 'My Methics',
  webDir: 'dist',
  plugins: {
    MLKitBarcodeScanning: {
      cameraNoPermissionMessage: 'Aplikasi membutuhkan izin kamera untuk memindai QR absensi.',
    },
  },
}

export default config
