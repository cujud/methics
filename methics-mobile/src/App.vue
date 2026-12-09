<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref } from 'vue'
import {
  AlertCircle,
  ArrowLeft,
  ArrowRight,
  Bell,
  Box,
  CalendarDays,
  Camera as CameraIcon,
  Check,
  ChevronRight,
  CircleCheck,
  ClipboardList,
  Clock3,
  Copy,
  Eye,
  EyeOff,
  GraduationCap,
  House,
  IdCard,
  KeyRound,
  LockKeyhole,
  LogOut,
  MapPin,
  QrCode,
  UserRound,
  UsersRound,
  Zap,
  X,
} from '@lucide/vue'
import {
  Camera as NativeCamera,
  CameraDirection,
  CameraResultType,
  CameraSource,
} from '@capacitor/camera'
import { BarcodeFormat, BarcodeScanner } from '@capacitor-mlkit/barcode-scanning'
import { Capacitor } from '@capacitor/core'
import { parseCheckInQr } from './checkInQr'
import { isValidStudentNim, normalizeStudentNim } from './studentNim'
import {
  ApiError,
  checkInWithFace,
  checkInWithQr,
  getMobileAttendance,
  getMobileHome,
  getMobileProfile,
  getMobileSchedule,
  loginMobile,
  logoutMobile,
  deleteMobileProfilePhoto,
  getMobileProfilePhoto,
  uploadMobileProfilePhoto,
  type AttendanceResponse,
  type CheckInResponse,
  type HomeResponse,
  type MobileSession,
  type ScheduleItem,
  type StudentProfile,
} from './services/methicsApi'
import { clearStoredSession, readStoredSession, storeSession } from './services/sessionStore'

type Screen = 'home' | 'schedule' | 'attendance' | 'profile' | 'camera'
type AttendanceFilter = 'Semua' | 'Hadir' | 'Terlambat' | 'Tidak hadir'
type CheckInMode = 'qr' | 'face'

interface ScannedQr {
  deviceId: string
  window: string
  code: string
}

const methicsWebOrigin = import.meta.env.VITE_METHICS_WEB_ORIGIN || 'https://dash.algorithmics.web.id'
const session = ref<MobileSession | null>(null)
const isInitializing = ref(true)
const loadingData = ref(false)
const loginBusy = ref(false)
const isCheckingIn = ref(false)
const dataLoadError = ref('')
const activeScreen = ref<Screen>('home')
const userId = ref('')
const password = ref('')
const passwordVisible = ref(false)
const rememberMe = ref(true)
const cameraMode = ref<CheckInMode>('qr')
const attendanceFilter = ref<AttendanceFilter>('Semua')
const selectedDate = ref(campusToday())
const toastMessage = ref('')
const toastType = ref<'success' | 'error'>('success')
const modal = ref<'forgot' | 'password' | 'logout' | null>(null)
const copiedNim = ref(false)
const student = ref<StudentProfile | null>(null)
const profilePhotoUrl = ref('')
const profilePhotoBusy = ref(false)
const profileCropSource = ref('')
const profileCropImageSize = reactive({ width: 0, height: 0 })
const profileCropScale = ref(1)
const profileCropOffset = reactive({ x: 0, y: 0 })
const profileCropDrag = ref<{ pointerId: number; x: number; y: number; offsetX: number; offsetY: number } | null>(null)
const profileCropViewport = ref<HTMLDivElement | null>(null)
const profileCropViewportSize = ref(280)
const homeData = ref<HomeResponse | null>(null)
const scheduleItems = ref<ScheduleItem[]>([])
const scheduleSemester = ref('')
const attendanceData = ref<AttendanceResponse | null>(null)
const scheduleChoice = ref<{ mode: CheckInMode; schedules: ScheduleItem[]; qr?: ScannedQr } | null>(null)
const checkInResult = ref<CheckInResponse | null>(null)

const navItems = [
  { id: 'home' as const, label: 'Beranda', icon: House },
  { id: 'schedule' as const, label: 'Jadwal', icon: CalendarDays },
  { id: 'attendance' as const, label: 'Absensi', icon: ClipboardList },
  { id: 'profile' as const, label: 'Profil', icon: UserRound },
]

const isLoggedIn = computed(() => session.value !== null)
const studentName = computed(() => student.value?.name ?? '')
const studentNim = computed(() => student.value?.nim ?? '')
const timeGreeting = computed(() => {
  const hour = new Date(Date.now() + 8 * 60 * 60 * 1000).getUTCHours()
  if (hour < 11) return 'Selamat pagi,'
  if (hour < 15) return 'Selamat siang,'
  if (hour < 18) return 'Selamat sore,'
  return 'Selamat malam,'
})
const studentInitials = computed(() => (studentName.value || studentNim.value || 'M')
  .split(/\s+/).slice(0, 2).map((part) => part[0]?.toUpperCase() ?? '').join(''))
const semesterSummary = computed(() => homeData.value?.semesterSummary ?? null)
const todaySchedules = computed(() => homeData.value?.today ?? [])
const firstTodaySchedule = computed(() => todaySchedules.value[0] ?? null)
const nextClass = computed(() => homeData.value?.nextClass ?? null)
const schedulesForSelectedDate = computed(() => scheduleItems.value.filter((item) => item.date === selectedDate.value))
const weekDays = computed(() => {
  const today = campusToday()
  const utcDate = new Date(`${today}T00:00:00Z`)
  const monday = shiftDate(today, -((utcDate.getUTCDay() + 6) % 7))
  return Array.from({ length: 7 }, (_, index) => {
    const date = shiftDate(monday, index)
    const dateObject = new Date(`${date}T00:00:00Z`)
    return {
      date,
      day: new Intl.DateTimeFormat('id-ID', { weekday: 'short', timeZone: 'UTC' }).format(dateObject),
      number: Number(date.slice(-2)),
      muted: date.slice(0, 7) !== today.slice(0, 7),
    }
  })
})
const selectedDateLabel = computed(() => formatLongDate(selectedDate.value))
const currentMonthLabel = computed(() => {
  const date = selectedDate.value
  return new Intl.DateTimeFormat('id-ID', { month: 'long', year: 'numeric', timeZone: 'UTC' })
    .format(new Date(`${date}T00:00:00Z`)).toLocaleUpperCase('id-ID')
})
const currentDateLabel = computed(() => formatLongDate(homeData.value?.date ?? campusToday()))
const courseSummaries = computed(() => attendanceData.value?.summaryByCourse ?? [])
const attendanceItems = computed(() => attendanceData.value?.items ?? [])
const profileCropImageStyle = computed(() => {
  if (!profileCropImageSize.width || !profileCropImageSize.height) return {}
  const scale = profileCropViewportSize.value / Math.min(profileCropImageSize.width, profileCropImageSize.height) * profileCropScale.value
  return {
    width: `${profileCropImageSize.width * scale}px`,
    height: `${profileCropImageSize.height * scale}px`,
    left: `calc(50% + ${profileCropOffset.x}px)`,
    top: `calc(50% + ${profileCropOffset.y}px)`,
  }
})
const availableCheckInSchedules = computed(() => todaySchedules.value)
const cameraSchedule = computed(() => nextClass.value ?? availableCheckInSchedules.value[0] ?? null)
const weekClassCount = computed(() => scheduleItems.value.filter((item) => item.date >= (weekDays.value[0]?.date ?? '') && item.date <= (weekDays.value[6]?.date ?? '')).length)
const statusIcon = computed(() => {
  if (firstTodaySchedule.value?.status === 'Hadir') return CircleCheck
  if (firstTodaySchedule.value?.status === 'Tidak hadir') return X
  if (firstTodaySchedule.value?.status === 'Terlambat' || firstTodaySchedule.value?.status === 'Sedang berlangsung') return Clock3
  return CalendarDays
})
const statusClass = computed(() => {
  if (firstTodaySchedule.value?.status === 'Hadir') return 'success'
  if (firstTodaySchedule.value?.status === 'Terlambat') return 'late'
  if (firstTodaySchedule.value?.status === 'Tidak hadir') return 'absent'
  return 'scheduled'
})

let toastTimer: ReturnType<typeof setTimeout> | undefined
function clearProfilePhoto() {
  if (profilePhotoUrl.value) URL.revokeObjectURL(profilePhotoUrl.value)
  profilePhotoUrl.value = ''
}

async function loadProfilePhoto(token: string, hasPhoto: boolean): Promise<boolean> {
  clearProfilePhoto()
  if (!hasPhoto) return true
  try {
    profilePhotoUrl.value = URL.createObjectURL(await getMobileProfilePhoto(token))
    return true
  } catch (error) {
    if (error instanceof ApiError && error.status === 401) {
      await handleProtectedError(error)
      return false
    }
    showToast(`Foto profil tidak dapat dimuat: ${errorMessage(error)}`, 'error')
    return false
  }
}

function showToast(message: string, type: 'success' | 'error' = 'success') {
  toastMessage.value = message
  toastType.value = type
  if (toastTimer) clearTimeout(toastTimer)
  toastTimer = setTimeout(() => { toastMessage.value = '' }, 3000)
}

function campusToday(): string {
  return new Date(Date.now() + 8 * 60 * 60 * 1000).toISOString().slice(0, 10)
}

function shiftDate(date: string, days: number): string {
  const value = new Date(`${date}T00:00:00Z`)
  value.setUTCDate(value.getUTCDate() + days)
  return value.toISOString().slice(0, 10)
}

function formatLongDate(date: string): string {
  const formatted = new Intl.DateTimeFormat('id-ID', {
    weekday: 'long',
    day: 'numeric',
    month: 'long',
    timeZone: 'UTC',
  }).format(new Date(`${date}T00:00:00Z`))
  return formatted.charAt(0).toLocaleUpperCase('id-ID') + formatted.slice(1)
}

function attendanceDetail(item: AttendanceResponse['items'][number]): string {
  const time = item.scannedAt
    ? new Intl.DateTimeFormat('id-ID', { hour: '2-digit', minute: '2-digit', timeZone: 'Asia/Makassar' }).format(new Date(item.scannedAt))
    : item.startTime
  return [time, item.room, item.reviewReason].filter(Boolean).join(' · ')
}

function scheduleStatusClass(status: string): string {
  if (status === 'Hadir') return 'green-pill'
  if (status === 'Terlambat') return 'orange-pill'
  if (status === 'Tidak hadir') return 'red-pill'
  if (status === 'Berikutnya' || status === 'Sedang berlangsung') return 'gold-pill'
  return 'gray-pill'
}

function nextClassCountdown(item: ScheduleItem): string {
  const startsAt = Date.parse(`${item.date}T${item.startTime}:00+08:00`)
  if (!Number.isFinite(startsAt)) return 'Scan wajah di kelas saat jadwal dimulai.'
  const minutes = Math.max(0, Math.ceil((startsAt - Date.now()) / 60_000))
  return minutes === 0
    ? 'Segera dimulai · scan wajah di kelas'
    : `Mulai ${minutes} menit lagi · scan wajah di kelas`
}

function attendanceRateClass(rate: number): string {
  if (rate < 80) return 'orange-text'
  if (rate < 90) return 'amber-text'
  return ''
}

function formatShortWeekday(date: string): string {
  return new Intl.DateTimeFormat('id-ID', { weekday: 'short', timeZone: 'UTC' })
    .format(new Date(`${date}T00:00:00Z`))
}

function getWeekRange(): { from: string; to: string } {
  const today = campusToday()
  const mondayOffset = (new Date(`${today}T00:00:00Z`).getUTCDay() + 6) % 7
  const from = shiftDate(today, -mondayOffset)
  return { from, to: shiftDate(from, 6) }
}

function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : 'Terjadi kesalahan yang tidak diketahui.'
}

async function handleProtectedError(error: unknown) {
  if (error instanceof ApiError && error.status === 401) {
    session.value = null
    student.value = null
    clearProfilePhoto()
    homeData.value = null
    scheduleItems.value = []
    attendanceData.value = null
    try {
      await clearStoredSession()
    } catch (storageError) {
      showToast(`Sesi berakhir, tetapi token lokal gagal dihapus: ${errorMessage(storageError)}`, 'error')
      return
    }
  }
  showToast(errorMessage(error), 'error')
}

async function loadMobileData(token: string) {
  loadingData.value = true
  dataLoadError.value = ''
  try {
    const range = getWeekRange()
    const [profile, home, schedule, attendance] = await Promise.all([
      getMobileProfile(token),
      getMobileHome(token),
      getMobileSchedule(token, range.from, range.to),
      getMobileAttendance(token, attendanceFilter.value),
    ])
    student.value = profile
    homeData.value = home
    scheduleItems.value = schedule.items
    scheduleSemester.value = schedule.semester
    attendanceData.value = attendance
    selectedDate.value = home.date
    await loadProfilePhoto(token, profile.hasPhoto)
  } catch (error) {
    dataLoadError.value = errorMessage(error)
    await handleProtectedError(error)
  } finally {
    loadingData.value = false
  }
}

async function login() {
  if (!userId.value.trim() || !password.value) {
    showToast('Masukkan NIM dan kata sandi terlebih dahulu.', 'error')
    return
  }
  const nim = normalizeStudentNim(userId.value)
  if (!isValidStudentNim(nim)) {
    showToast('NIM harus 1-20 karakter: huruf, angka, titik, garis bawah, atau strip.', 'error')
    return
  }
  loginBusy.value = true
  try {
    const result = await loginMobile(nim, password.value)
    try {
      await storeSession(result.session, rememberMe.value)
    } catch (storageError) {
      try {
        await logoutMobile(result.session.accessToken)
      } catch (revokeError) {
        showToast(`Token gagal disimpan (${errorMessage(storageError)}); pencabutan di server juga gagal (${errorMessage(revokeError)}).`, 'error')
        return
      }
      throw storageError
    }
    session.value = result.session
    password.value = ''
    activeScreen.value = 'home'
    await loadMobileData(result.session.accessToken)
  } catch (error) {
    showToast(errorMessage(error), 'error')
  } finally {
    loginBusy.value = false
  }
}

function navigate(screen: Screen) {
  activeScreen.value = screen
  window.scrollTo({ top: 0, behavior: 'smooth' })
  if (!session.value) return
  if (screen === 'home') void refreshHome()
  if (screen === 'schedule') void refreshSchedule()
  if (screen === 'attendance') void refreshAttendance()
}

async function refreshHome() {
  if (!session.value) return
  try {
    homeData.value = await getMobileHome(session.value.accessToken)
  } catch (error) {
    await handleProtectedError(error)
  }
}

async function refreshSchedule() {
  if (!session.value) return
  try {
    const range = getWeekRange()
    const response = await getMobileSchedule(session.value.accessToken, range.from, range.to)
    scheduleItems.value = response.items
    scheduleSemester.value = response.semester
  } catch (error) {
    await handleProtectedError(error)
  }
}

async function refreshAttendance() {
  if (!session.value) return
  try {
    attendanceData.value = await getMobileAttendance(session.value.accessToken, attendanceFilter.value)
  } catch (error) {
    await handleProtectedError(error)
  }
}

function setAttendanceFilter(value: AttendanceFilter) {
  attendanceFilter.value = value
  void refreshAttendance()
}

async function signOut() {
  const currentSession = session.value
  session.value = null
  student.value = null
  clearProfilePhoto()
  homeData.value = null
  scheduleItems.value = []
  attendanceData.value = null
  modal.value = null
  activeScreen.value = 'home'
  try {
    await clearStoredSession()
  } catch (error) {
    showToast(`Token lokal gagal dihapus: ${errorMessage(error)}`, 'error')
  }
  if (!currentSession) return
  try {
    await logoutMobile(currentSession.accessToken)
  } catch (error) {
    showToast(`Keluar di perangkat berhasil, tetapi sesi server belum dicabut: ${errorMessage(error)}`, 'error')
  }
}

async function changeProfilePhoto() {
  if (!session.value || profilePhotoBusy.value) return
  profilePhotoBusy.value = true
  try {
    const photo = await NativeCamera.getPhoto({
      quality: 82,
      width: 1200,
      height: 1200,
      resultType: CameraResultType.DataUrl,
      source: CameraSource.Photos,
      correctOrientation: true,
    })
    if (!photo.dataUrl) throw new Error('Foto yang dipilih tidak dapat dibaca.')
    await openProfilePhotoCrop(photo.dataUrl)
  } catch (error) {
    showToast(errorMessage(error), 'error')
  } finally {
    profilePhotoBusy.value = false
  }
}

async function removeProfilePhoto() {
  if (!session.value || !student.value?.hasPhoto || profilePhotoBusy.value) return
  profilePhotoBusy.value = true
  try {
    const storageCleaned = await deleteMobileProfilePhoto(session.value.accessToken)
    clearProfilePhoto()
    student.value = { ...student.value, hasPhoto: false }
    showToast(
      storageCleaned
        ? 'Foto profil berhasil dihapus.'
        : 'Foto dihapus dari profil, tetapi belum dapat dihapus dari storage.',
      storageCleaned ? 'success' : 'error',
    )
  } catch (error) {
    showToast(errorMessage(error), 'error')
  } finally {
    profilePhotoBusy.value = false
  }
}

function constrainProfileCropOffset() {
  if (!profileCropImageSize.width || !profileCropImageSize.height) return
  const viewportSize = profileCropViewportSize.value
  const scale = viewportSize / Math.min(profileCropImageSize.width, profileCropImageSize.height) * profileCropScale.value
  const maxX = Math.max(0, (profileCropImageSize.width * scale - viewportSize) / 2)
  const maxY = Math.max(0, (profileCropImageSize.height * scale - viewportSize) / 2)
  profileCropOffset.x = Math.min(maxX, Math.max(-maxX, profileCropOffset.x))
  profileCropOffset.y = Math.min(maxY, Math.max(-maxY, profileCropOffset.y))
}

async function openProfilePhotoCrop(dataUrl: string) {
  const image = new Image()
  await new Promise<void>((resolve, reject) => {
    image.onload = () => resolve()
    image.onerror = () => reject(new Error('Foto yang dipilih tidak dapat dibaca.'))
    image.src = dataUrl
  })
  profileCropImageSize.width = image.naturalWidth
  profileCropImageSize.height = image.naturalHeight
  profileCropScale.value = 1
  profileCropOffset.x = 0
  profileCropOffset.y = 0
  profileCropSource.value = dataUrl
  await nextTick()
  profileCropViewportSize.value = profileCropViewport.value?.getBoundingClientRect().width || 280
}

function moveProfileCropPointer(event: PointerEvent) {
  const drag = profileCropDrag.value
  if (!drag || drag.pointerId !== event.pointerId) return
  profileCropOffset.x = drag.offsetX + event.clientX - drag.x
  profileCropOffset.y = drag.offsetY + event.clientY - drag.y
  constrainProfileCropOffset()
}

function startProfileCropPointer(event: PointerEvent) {
  event.preventDefault()
  const target = event.currentTarget
  if (target instanceof HTMLElement) target.setPointerCapture(event.pointerId)
  profileCropDrag.value = {
    pointerId: event.pointerId,
    x: event.clientX,
    y: event.clientY,
    offsetX: profileCropOffset.x,
    offsetY: profileCropOffset.y,
  }
}

function finishProfileCropPointer() {
  profileCropDrag.value = null
}

function closeProfilePhotoCrop() {
  profileCropSource.value = ''
  profileCropImageSize.width = 0
  profileCropImageSize.height = 0
  profileCropDrag.value = null
}

async function croppedProfilePhoto(): Promise<Blob> {
  const image = new Image()
  await new Promise<void>((resolve, reject) => {
    image.onload = () => resolve()
    image.onerror = () => reject(new Error('Foto yang dipilih tidak dapat dibaca.'))
    image.src = profileCropSource.value
  })
  const viewportSize = profileCropViewportSize.value
  const scale = viewportSize / Math.min(image.naturalWidth, image.naturalHeight) * profileCropScale.value
  const renderedWidth = image.naturalWidth * scale
  const renderedHeight = image.naturalHeight * scale
  const left = (viewportSize - renderedWidth) / 2 + profileCropOffset.x
  const top = (viewportSize - renderedHeight) / 2 + profileCropOffset.y
  const sourceSize = viewportSize / scale
  const sourceX = Math.min(image.naturalWidth - sourceSize, Math.max(0, -left / scale))
  const sourceY = Math.min(image.naturalHeight - sourceSize, Math.max(0, -top / scale))
  const canvas = document.createElement('canvas')
  canvas.width = 512
  canvas.height = 512
  const context = canvas.getContext('2d')
  if (!context) throw new Error('Pemotongan foto tidak dapat dimulai di perangkat ini.')
  context.drawImage(image, sourceX, sourceY, sourceSize, sourceSize, 0, 0, canvas.width, canvas.height)
  const result = await new Promise<Blob>((resolve, reject) => {
    canvas.toBlob((blob) => {
      if (blob) resolve(blob)
      else reject(new Error('Foto hasil crop tidak dapat dibuat.'))
    }, 'image/jpeg', 0.88)
  })
  if (result.size > 2 * 1024 * 1024) throw new Error('Ukuran hasil foto maksimal 2 MB.')
  return result
}

async function saveCroppedProfilePhoto() {
  if (!session.value || !profileCropSource.value || profilePhotoBusy.value) return
  profilePhotoBusy.value = true
  try {
    const image = await croppedProfilePhoto()
    const previousPhotoRemoved = await uploadMobileProfilePhoto(session.value.accessToken, image)
    if (student.value) student.value = { ...student.value, hasPhoto: true }
    closeProfilePhotoCrop()
    const photoLoaded = await loadProfilePhoto(session.value.accessToken, true)
    if (photoLoaded && !previousPhotoRemoved) {
      showToast('Foto diperbarui, tetapi foto lama belum terhapus dari storage.', 'error')
    } else if (photoLoaded) {
      showToast('Foto profil berhasil diperbarui.')
    }
  } catch (error) {
    showToast(errorMessage(error), 'error')
  } finally {
    profilePhotoBusy.value = false
  }
}

async function startQrScan() {
  if (!Capacitor.isNativePlatform()) {
    showToast('Pemindaian QR tersedia setelah aplikasi dijalankan di Android.', 'error')
    return
  }
  if (!session.value) {
    showToast('Masuk terlebih dahulu untuk melakukan absensi.', 'error')
    return
  }
  try {
    const supported = await BarcodeScanner.isSupported()
    if (!supported.supported) {
      showToast('Pemindai QR tidak didukung pada perangkat ini.', 'error')
      return
    }
    const permission = await BarcodeScanner.requestPermissions()
    if (permission.camera !== 'granted') {
      showToast('Izin kamera diperlukan untuk memindai QR.', 'error')
      return
    }
    const result = await BarcodeScanner.scan({ formats: [BarcodeFormat.QrCode] })
    if (result.barcodes.length === 0) return
    const qrUrl = parseCheckInQr(result.barcodes[0].rawValue, methicsWebOrigin)
    const qr: ScannedQr = {
      deviceId: qrUrl.searchParams.get('d') ?? '',
      window: qrUrl.searchParams.get('w') ?? '',
      code: qrUrl.searchParams.get('c') ?? '',
    }
    const schedules = availableCheckInSchedules.value.filter((item) => item.deviceId === qr.deviceId)
    if (schedules.length === 0) {
      showToast('Tidak ada jadwal hari ini yang cocok dengan perangkat QR.', 'error')
      return
    }
    requestCheckInSchedule('qr', schedules, qr)
  } catch (error) {
    showToast(errorMessage(error), 'error')
  }
}

function startFaceCheckIn() {
  const schedules = availableCheckInSchedules.value
  if (schedules.length === 0) {
    showToast('Tidak ada jadwal kuliah hari ini untuk absensi.', 'error')
    return
  }
  requestCheckInSchedule('face', schedules)
}

function requestCheckInSchedule(mode: CheckInMode, schedules: ScheduleItem[], qr?: ScannedQr) {
  if (schedules.length === 1) {
    void submitCheckIn(mode, schedules[0], qr)
    return
  }
  scheduleChoice.value = { mode, schedules, qr }
}

function chooseCheckInSchedule(schedule: ScheduleItem) {
  const choice = scheduleChoice.value
  scheduleChoice.value = null
  if (choice) void submitCheckIn(choice.mode, schedule, choice.qr)
}

function dataUrlToBlob(dataUrl: string): Blob {
  const [header, encoded] = dataUrl.split(',', 2)
  const mimeType = /^data:(image\/(?:jpeg|png));base64$/i.exec(header)?.[1]
  if (!mimeType || !encoded) throw new Error('Foto kamera tidak memiliki format gambar yang didukung.')
  const binary = atob(encoded)
  const bytes = new Uint8Array(binary.length)
  for (let index = 0; index < binary.length; index += 1) bytes[index] = binary.charCodeAt(index)
  return new Blob([bytes], { type: mimeType })
}

async function captureFaceFrames(): Promise<Blob[]> {
  const permission = await NativeCamera.requestPermissions({ permissions: ['camera'] })
  if (permission.camera !== 'granted') throw new Error('Izin kamera diperlukan untuk verifikasi wajah.')
  const images: Blob[] = []
  for (let index = 0; index < 3; index += 1) {
    showToast(`Ambil foto ${index + 1} dari 3. Pastikan wajah terlihat jelas.`)
    const photo = await NativeCamera.getPhoto({
      quality: 72,
      width: 1280,
      height: 1280,
      resultType: CameraResultType.DataUrl,
      source: CameraSource.Camera,
      direction: CameraDirection.Front,
      correctOrientation: true,
      promptLabelHeader: `Verifikasi wajah · Foto ${index + 1} dari 3`,
    })
    if (!photo.dataUrl) throw new Error(`Foto ke-${index + 1} tidak dapat dibaca.`)
    const image = dataUrlToBlob(photo.dataUrl)
    if (image.size === 0 || image.size > 4 * 1024 * 1024) {
      throw new Error(`Foto ke-${index + 1} kosong atau melebihi batas 4 MB.`)
    }
    images.push(image)
  }
  return images
}

async function submitCheckIn(mode: CheckInMode, schedule: ScheduleItem, qr?: ScannedQr) {
  if (!session.value) {
    showToast('Sesi login berakhir. Silakan masuk kembali.', 'error')
    return
  }
  isCheckingIn.value = true
  try {
    const images = await captureFaceFrames()
    checkInResult.value = mode === 'qr' && qr
      ? await checkInWithQr(session.value.accessToken, schedule.scheduleId, qr, images)
      : await checkInWithFace(session.value.accessToken, schedule.scheduleId, images)
    activeScreen.value = 'attendance'
    await loadMobileData(session.value.accessToken)
    showToast(checkInResult.value.message, checkInResult.value.status === 'Hadir' || checkInResult.value.status === 'Terlambat' ? 'success' : 'error')
  } catch (error) {
    await handleProtectedError(error)
  } finally {
    isCheckingIn.value = false
  }
}

async function copyNim() {
  try {
    await navigator.clipboard.writeText(studentNim.value)
    copiedNim.value = true
    setTimeout(() => { copiedNim.value = false }, 1600)
  } catch {
    showToast('Tidak dapat menyalin NIM pada perangkat ini.', 'error')
  }
}

onMounted(async () => {
  localStorage.removeItem('methics-session')
  try {
    const savedSession = await readStoredSession()
    if (savedSession) {
      session.value = savedSession
      await loadMobileData(savedSession.accessToken)
    }
  } catch (error) {
    try {
      await clearStoredSession()
    } catch (storageError) {
      showToast(`Sesi tersimpan tidak dapat dibaca atau dihapus: ${errorMessage(storageError)}`, 'error')
    }
    if (!toastMessage.value) showToast(errorMessage(error), 'error')
  } finally {
    isInitializing.value = false
  }
})
</script>

<template>
  <main v-if="isInitializing" class="login-page">
    <section class="login-hero">
      <img class="brand-mark" src="/methics-logo.png" alt="My Methics" />
      <p class="eyebrow gold">STUDENT ATTENDANCE</p>
      <h1>Memeriksa sesi.</h1>
      <p class="hero-copy">Menghubungkan aplikasi ke layanan Methics...</p>
    </section>
  </main>
  <main v-else-if="!isLoggedIn" class="login-page">
    <section class="login-hero">
      <img class="brand-mark" src="/methics-logo.png" alt="My Methics" />
      <p class="eyebrow gold">STUDENT ATTENDANCE</p>
      <h1>Selamat datang<br />kembali.</h1>
      <p class="hero-copy">Masuk dengan NIM dan kata sandi dari kampus untuk melihat kehadiranmu.</p>
    </section>
    <form class="login-card" @submit.prevent="login">
      <label class="field-label" for="nim">NIM</label>
      <div class="input-wrap">
        <IdCard :size="18" />
        <input id="nim" v-model="userId" autocomplete="username" inputmode="text" maxlength="20" autocapitalize="characters" spellcheck="false" placeholder="Contoh: D121211001" />
      </div>
      <label class="field-label" for="password">KATA SANDI</label>
      <div class="input-wrap">
        <LockKeyhole :size="18" />
        <input id="password" v-model="password" :type="passwordVisible ? 'text' : 'password'" autocomplete="current-password" placeholder="Masukkan kata sandi" />
        <button class="icon-button" type="button" aria-label="Tampilkan kata sandi" @click="passwordVisible = !passwordVisible">
          <Eye v-if="!passwordVisible" :size="18" /><EyeOff v-else :size="18" />
        </button>
      </div>
      <div class="login-options">
        <label class="check-label"><input v-model="rememberMe" type="checkbox" /><span class="custom-check"><Check :size="13" /></span>Tetap masuk</label>
        <button class="text-button" type="button" @click="modal = 'forgot'">Lupa kata sandi?</button>
      </div>
      <button class="primary-button login-submit" type="submit" :disabled="loginBusy"><span>{{ loginBusy ? 'Menghubungkan...' : 'Masuk' }}</span><span class="button-arrow"><ArrowRight :size="19" /></span></button>
      <p class="login-note">Akun dibuat oleh admin kampus. Belum punya akun? Hubungi bagian akademik.</p>
      <div class="school-mark"></div>
      <p class="school-name">Institut Teknologi Bacharuddin Jusuf Habibie</p>
    </form>
    <Transition name="toast"><div v-if="toastMessage" :class="['toast-message', toastType]"><CircleCheck v-if="toastType === 'success'" :size="18" /><AlertCircle v-else :size="18" />{{ toastMessage }}</div></Transition>
    <div v-if="modal === 'forgot'" class="modal-backdrop" @click.self="modal = null">
      <section class="modal-card">
        <button class="modal-close" aria-label="Tutup" @click="modal = null"><X :size="19" /></button>
        <div class="modal-icon"><KeyRound :size="22" /></div>
        <h2>Lupa kata sandi?</h2>
        <p>Silakan hubungi bagian akademik kampus untuk mengatur ulang kata sandi mobile akunmu.</p>
        <button class="primary-button modal-primary" @click="modal = null">Mengerti <Check :size="17" /></button>
      </section>
    </div>
  </main>

  <main v-else class="app-shell" :class="{ 'camera-shell': activeScreen === 'camera' }">
    <template v-if="activeScreen === 'home'">
      <header class="home-header decorated">
        <div class="header-top"><p class="eyebrow gold">STUDENT ATTENDANCE</p><button class="notification-button" aria-label="Notifikasi" @click="showToast('Belum ada notifikasi baru.')"><Bell :size="19" /><span></span></button></div>
        <div class="welcome-row">
          <div class="avatar small-avatar"><img v-if="profilePhotoUrl" :src="profilePhotoUrl" alt="" />{{ profilePhotoUrl ? '' : studentInitials }}</div>
          <div><p class="muted light">{{ timeGreeting }}</p><h2>{{ studentName }}</h2><p class="muted light small-copy">{{ currentDateLabel }} · {{ student?.program }}</p></div>
        </div>
      </header>
      <section class="content home-content">
        <div v-if="dataLoadError" class="card error-banner"><AlertCircle :size="18" /><span>{{ dataLoadError }}</span><button aria-label="Muat ulang" @click="refreshHome">Coba lagi</button></div>
        <div v-if="loadingData" class="empty-state">Memuat data dari server...</div>
        <article v-else-if="firstTodaySchedule" class="card status-card">
          <div :class="['status-icon', `${statusClass}-icon`]"><component :is="statusIcon" :size="21" /></div>
          <div class="status-main"><p class="eyebrow dark-eyebrow">STATUS HARI INI</p><h3 :class="statusClass">{{ firstTodaySchedule.status }}</h3><p class="muted">{{ firstTodaySchedule.courseName }} · {{ firstTodaySchedule.startTime }}–{{ firstTodaySchedule.endTime }} · {{ firstTodaySchedule.status === 'Tidak hadir' ? 'tanpa scan' : firstTodaySchedule.room }}</p></div>
          <button class="status-action" @click="navigate('attendance')">{{ firstTodaySchedule.status === 'Tidak hadir' ? 'Sudah hadir? Hubungi admin' : 'Lihat riwayat' }}</button>
        </article>
        <article v-else class="card status-card">
          <div class="status-icon"><CalendarDays :size="21" /></div>
          <div class="status-main"><p class="eyebrow dark-eyebrow">STATUS HARI INI</p><h3>Tidak ada jadwal</h3><p class="muted">Belum ada kelas terjadwal hari ini.</p></div>
        </article>
        <button v-if="nextClass" class="next-class" @click="navigate('schedule')">
          <span class="time-chip"><strong>{{ nextClass.startTime }}</strong><small>WITA</small></span>
          <span class="next-class-copy"><small>Kelas berikutnya</small><strong>{{ nextClass.courseName }}</strong><small>{{ nextClass.room }} · {{ nextClass.lecturer }}</small></span>
          <span class="next-chevron"><ChevronRight :size="21" /></span>
        </button>
        <article class="card semester-card">
          <div class="progress-ring"><span>{{ Math.round(semesterSummary?.attendanceRate ?? 0) }}%</span></div>
          <div class="semester-details"><p class="eyebrow dark-eyebrow">SEMESTER {{ homeData?.semester || '' }}</p><div class="stats-row"><div><strong>{{ semesterSummary?.hadir ?? 0 }}</strong><small>Hadir</small></div><div><strong class="amber-text">{{ semesterSummary?.terlambat ?? 0 }}</strong><small>Terlambat</small></div><div><strong class="danger">{{ semesterSummary?.tidakHadir ?? 0 }}</strong><small>Tidak hadir</small></div></div></div>
        </article>
      </section>
    </template>

    <template v-else-if="activeScreen === 'schedule'">
      <header class="section-header decorated schedule-header">
        <p class="eyebrow gold">JADWAL KULIAH</p>
        <div class="schedule-title"><div><h1>{{ currentMonthLabel }}</h1><p class="muted light">Semester {{ scheduleSemester || homeData?.semester }}</p></div><span class="week-chip">{{ weekClassCount }} kelas minggu ini</span></div>
        <div class="week-strip">
          <button v-for="day in weekDays" :key="day.date" :class="['day-chip', { selected: selectedDate === day.date, muted: day.muted }]" @click="selectedDate = day.date"><small>{{ day.day }}</small><strong>{{ day.number }}</strong><i></i></button>
        </div>
      </header>
      <section class="content schedule-content">
        <div class="list-heading"><h3>{{ selectedDateLabel }}</h3><button @click="selectedDate = campusToday()">Hari ini</button></div>
        <article v-for="item in schedulesForSelectedDate" :key="item.scheduleId" :class="['schedule-row', { next: item.status === 'Berikutnya' || item.status === 'Sedang berlangsung' }]">
          <div class="class-time"><strong>{{ item.startTime }}</strong><small>{{ item.endTime }}</small></div>
          <div class="class-card">
            <div class="class-card-top"><h3>{{ item.courseName }}</h3><span :class="['pill', scheduleStatusClass(item.status)]">{{ item.status }}</span></div>
            <p class="class-location"><MapPin :size="14" />{{ item.room }} · {{ item.lecturer }}</p>
            <div v-if="item.status === 'Berikutnya'" class="countdown"><Clock3 :size="13" />{{ nextClassCountdown(item) }}</div>
          </div>
        </article>
        <div v-if="!loadingData && schedulesForSelectedDate.length === 0" class="empty-state">Tidak ada jadwal kuliah pada tanggal ini.</div>
        <div v-if="loadingData" class="empty-state">Memuat jadwal...</div>
      </section>
    </template>

    <template v-else-if="activeScreen === 'attendance'">
      <header class="section-header decorated attendance-header">
        <div class="attendance-title-row"><div><p class="eyebrow gold">RIWAYAT ABSENSI</p><h1>Kehadiranmu</h1></div><span class="semester-chip">{{ attendanceData?.semester || homeData?.semester }}</span></div>
        <div class="filter-tabs">
          <button v-for="filter in ['Semua', 'Hadir', 'Terlambat', 'Tidak hadir'] as const" :key="filter" :class="{ active: attendanceFilter === filter }" @click="setAttendanceFilter(filter)">{{ filter }}</button>
        </div>
      </header>
      <section class="content attendance-content">
        <p class="eyebrow section-label">REKAP PER MATA KULIAH</p>
        <div class="subject-stats">
          <article v-for="course in courseSummaries" :key="course.courseCode" class="card subject-stat">
            <small>{{ course.courseName }}</small><strong :class="attendanceRateClass(course.attendanceRate)">{{ Math.round(course.attendanceRate) }}%</strong>
            <i :class="['stat-bar', { mid: course.attendanceRate < 90 && course.attendanceRate >= 80, low: course.attendanceRate < 80 }]" :style="`--rate: ${Math.min(100, Math.max(0, course.attendanceRate))}%`"></i>
            <small :class="attendanceRateClass(course.attendanceRate)">{{ course.hadir + course.terlambat }}/{{ course.total }} hadir</small>
          </article>
        </div>
        <p class="eyebrow section-label month-label">{{ currentMonthLabel }}</p>
        <div class="card records-card">
          <article v-for="record in attendanceItems" :key="`${record.scheduleId}-${record.date}`" class="record-row">
            <div class="record-date"><small>{{ formatShortWeekday(record.date) }}</small><strong>{{ record.date.slice(-2) }}</strong></div>
            <div class="record-main"><strong>{{ record.courseName }}</strong><small>{{ attendanceDetail(record) }}</small></div>
            <span :class="['pill', record.status === 'Hadir' ? 'green-pill' : record.status === 'Terlambat' ? 'orange-pill' : 'red-pill']">{{ record.status }}</span>
          </article>
          <div v-if="!loadingData && attendanceItems.length === 0" class="empty-state">Belum ada catatan untuk kategori ini.</div>
          <div v-if="loadingData" class="empty-state">Memuat riwayat absensi...</div>
        </div>
      </section>
    </template>

    <template v-else-if="activeScreen === 'profile'">
      <header class="profile-header decorated">
        <p class="eyebrow gold">PROFIL</p>
        <div class="avatar profile-avatar"><img v-if="profilePhotoUrl" :src="profilePhotoUrl" alt="Foto profil" />{{ profilePhotoUrl ? '' : studentInitials }}<span><Check :size="13" /></span></div>
        <h1>{{ studentName }}</h1>
        <p class="muted light">{{ student?.program }}</p>
        <div class="profile-tags"><span>Mahasiswa aktif</span><span v-if="homeData?.semester">Semester {{ homeData.semester }}</span></div>
        <div class="profile-photo-actions">
          <button type="button" :disabled="profilePhotoBusy" @click="changeProfilePhoto"><CameraIcon :size="15" />{{ profilePhotoBusy ? 'Memproses...' : student?.hasPhoto ? 'Ganti foto' : 'Tambah foto' }}</button>
          <button v-if="student?.hasPhoto" type="button" :disabled="profilePhotoBusy" @click="removeProfilePhoto"><X :size="15" />Hapus</button>
        </div>
      </header>
      <section class="content profile-content">
        <div class="card profile-summary"><div><strong>{{ Math.round(semesterSummary?.attendanceRate ?? 0) }}%</strong><small>Kehadiran</small></div><div><strong>{{ semesterSummary?.hadir ?? 0 }}</strong><small>Hadir</small></div><div><strong class="amber-text">{{ semesterSummary?.terlambat ?? 0 }}</strong><small>Terlambat</small></div></div>
        <p class="eyebrow section-label">DATA AKADEMIK</p>
        <div class="card detail-card">
          <div class="detail-row"><span class="detail-icon"><IdCard :size="17" /></span><div><small>NIM</small><strong>{{ studentNim }}</strong></div><button class="copy-button" aria-label="Salin NIM" @click="copyNim"><Check v-if="copiedNim" :size="17" /><Copy v-else :size="17" /></button></div>
          <div class="detail-row"><span class="detail-icon"><GraduationCap :size="18" /></span><div><small>Program studi</small><strong>{{ student?.program }}</strong></div><ChevronRight :size="17" /></div>
          <div class="detail-row"><span class="detail-icon"><UsersRound :size="17" /></span><div><small>Kelas</small><strong>{{ student?.class.name }}</strong></div><ChevronRight :size="17" /></div>
        </div>
        <p class="eyebrow section-label security-label">KEAMANAN</p>
        <button class="card detail-card security-row" @click="modal = 'password'"><span class="detail-icon"><LockKeyhole :size="17" /></span><strong>Ubah kata sandi</strong><ChevronRight :size="17" /></button>
        <button class="logout-button" @click="modal = 'logout'"><LogOut :size="17" />Keluar</button>
      </section>
    </template>

    <section v-else class="camera-page">
      <div class="camera-topbar"><button class="camera-back" aria-label="Kembali" @click="navigate('home')"><ArrowLeft :size="20" /></button><strong>{{ cameraMode === 'qr' ? 'Scan QR' : 'Mode AR' }}</strong><button class="camera-back" aria-label="Lampu kilat" @click="showToast('Lampu kilat tersedia saat pemindai QR aktif.')"><Zap :size="19" /></button></div>
      <div class="camera-visual">
        <div class="scan-panel"></div>
        <div class="scan-frame"><i></i><i></i><i></i><i></i><span></span></div>
        <article v-if="cameraMode === 'face' && cameraSchedule" class="ar-card">
          <div class="ar-card-title"><strong>Ruang {{ cameraSchedule.room }}</strong><span class="pill gold-pill">Kelasmu</span></div>
          <strong class="ar-subject">{{ cameraSchedule.courseName }}</strong>
          <small>{{ cameraSchedule.startTime }}–{{ cameraSchedule.endTime }} · {{ cameraSchedule.lecturer }}</small>
          <div class="ar-countdown"><Clock3 :size="13" />{{ cameraSchedule.status === 'Berikutnya' ? nextClassCountdown(cameraSchedule) : 'Kamu belum absen' }}</div>
          <span class="ar-pointer"></span>
        </article>
      </div>
      <div v-if="cameraMode === 'qr'" class="camera-instructions"><h2>Arahkan ke kode QR</h2><p>QR kelas akan divalidasi oleh server. Setelah itu, ambil tiga foto untuk verifikasi wajah.</p></div>
      <div v-else class="ar-status"><span></span>Pemindai wajah · Aktif · {{ cameraSchedule?.deviceId || 'ID perangkat' }}</div>
      <div class="camera-controls">
        <div class="mode-switch"><button :class="{ active: cameraMode === 'qr' }" :disabled="isCheckingIn" @click="cameraMode = 'qr'"><QrCode :size="15" />Scan QR</button><button :class="{ active: cameraMode === 'face' }" :disabled="isCheckingIn" @click="cameraMode = 'face'"><Box :size="15" />AR</button></div>
        <button v-if="cameraMode === 'qr'" class="scan-action" :disabled="isCheckingIn" @click="startQrScan"><CameraIcon :size="17" /> Mulai scan QR</button>
        <button v-else class="scan-action" :disabled="isCheckingIn" @click="startFaceCheckIn"><CameraIcon :size="17" />{{ isCheckingIn ? 'Memproses...' : 'Mulai verifikasi wajah' }}</button>
        <p>Kamera hanya aktif saat pemindaian atau pengambilan foto.</p>
      </div>
    </section>

    <nav v-if="activeScreen !== 'camera'" class="bottom-nav" aria-label="Navigasi utama">
      <button v-for="item in navItems.slice(0, 2)" :key="item.id" :class="{ active: activeScreen === item.id }" @click="navigate(item.id)"><span><component :is="item.icon" :size="19" /></span><small>{{ item.label }}</small></button>
      <button class="camera-nav" aria-label="Buka kamera" @click="navigate('camera')"><span><CameraIcon :size="21" /></span></button>
      <button v-for="item in navItems.slice(2)" :key="item.id" :class="{ active: activeScreen === item.id }" @click="navigate(item.id)"><span><component :is="item.icon" :size="19" /></span><small>{{ item.label }}</small></button>
    </nav>

    <Transition name="toast"><div v-if="toastMessage" :class="['toast-message', toastType]"><CircleCheck v-if="toastType === 'success'" :size="18" /><AlertCircle v-else :size="18" />{{ toastMessage }}</div></Transition>
    <div v-if="profileCropSource" class="modal-backdrop" @click.self="closeProfilePhotoCrop">
      <section class="modal-card profile-crop-card">
        <button class="modal-close" aria-label="Batal crop foto" @click="closeProfilePhotoCrop"><X :size="19" /></button>
        <div class="modal-icon"><CameraIcon :size="22" /></div>
        <h2>Atur foto profil</h2>
        <p>Geser foto untuk memilih bagian yang ingin ditampilkan. Hasilnya akan dipotong persegi 1:1.</p>
        <div
          ref="profileCropViewport"
          class="profile-crop-viewport"
          @pointerdown="startProfileCropPointer"
          @pointermove="moveProfileCropPointer"
          @pointerup="finishProfileCropPointer"
          @pointercancel="finishProfileCropPointer"
          @lostpointercapture="finishProfileCropPointer"
        >
          <img :src="profileCropSource" :style="profileCropImageStyle" alt="Pratinjau crop foto profil" draggable="false" />
          <span class="profile-crop-outline"></span>
        </div>
        <label class="profile-crop-zoom">Zoom
          <input v-model.number="profileCropScale" type="range" min="1" max="3" step="0.01" @input="constrainProfileCropOffset" />
        </label>
        <div class="profile-crop-actions">
          <button class="secondary-button" type="button" :disabled="profilePhotoBusy" @click="closeProfilePhotoCrop">Batal</button>
          <button class="primary-button" type="button" :disabled="profilePhotoBusy" @click="saveCroppedProfilePhoto">{{ profilePhotoBusy ? 'Mengunggah...' : 'Gunakan foto' }}</button>
        </div>
      </section>
    </div>
    <div v-if="scheduleChoice" class="modal-backdrop" @click.self="scheduleChoice = null">
      <section class="modal-card">
        <button class="modal-close" aria-label="Tutup" @click="scheduleChoice = null"><X :size="19" /></button>
        <div class="modal-icon"><CalendarDays :size="22" /></div>
        <h2>Pilih jadwal absensi</h2>
        <p>Pilih jadwal yang sesuai. Server akan memeriksa status dan waktu absensi.</p>
        <div class="schedule-choice-list">
          <button v-for="schedule in scheduleChoice.schedules" :key="schedule.scheduleId" class="primary-button modal-primary" @click="chooseCheckInSchedule(schedule)">{{ schedule.courseName }} · {{ schedule.startTime }}</button>
        </div>
      </section>
    </div>
    <div v-if="modal" class="modal-backdrop" @click.self="modal = null">
      <section class="modal-card">
        <button class="modal-close" aria-label="Tutup" @click="modal = null"><X :size="19" /></button>
        <div class="modal-icon"><KeyRound v-if="modal !== 'logout'" :size="22" /><LogOut v-else :size="22" /></div>
        <h2>{{ modal === 'forgot' ? 'Lupa kata sandi?' : modal === 'password' ? 'Ubah kata sandi' : 'Keluar dari akun?' }}</h2>
        <p v-if="modal === 'forgot'">Silakan hubungi bagian akademik kampus untuk mengatur ulang kata sandi akunmu.</p>
        <p v-else-if="modal === 'password'">Pengaturan kata sandi akun dikelola oleh admin kampus. Hubungi bagian akademik untuk bantuan.</p>
        <p v-else>Anda perlu masuk kembali untuk melihat data kehadiran.</p>
        <button v-if="modal === 'logout'" class="primary-button modal-primary" @click="signOut">Ya, keluar <ArrowRight :size="17" /></button>
        <button v-else class="primary-button modal-primary" @click="modal = null">Mengerti <Check :size="17" /></button>
      </section>
    </div>
  </main>
</template>
