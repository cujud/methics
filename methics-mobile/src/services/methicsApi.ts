export interface MobileSession {
  accessToken: string
  expiresAt: string
}

export interface StudentProfile {
  id: string
  nim: string
  name: string
  program: string
  hasPhoto: boolean
  class: {
    id: string
    name: string
  }
}

export interface ScheduleItem {
  date: string
  scheduleId: string
  courseCode: string
  courseName: string
  classId: string
  room: string
  lecturer: string
  dayOfWeek: number
  startTime: string
  endTime: string
  status: string
  deviceId: string
}

export interface SemesterSummary {
  hadir: number
  terlambat: number
  tidakHadir: number
  total: number
  attendanceRate: number
}

export interface HomeResponse {
  date: string
  semester: string
  today: ScheduleItem[]
  nextClass: ScheduleItem | null
  semesterSummary: SemesterSummary
}

export interface CourseSummary {
  courseCode: string
  courseName: string
  hadir: number
  terlambat: number
  tidakHadir: number
  total: number
  attendanceRate: number
}

export interface AttendanceItem extends ScheduleItem {
  scannedAt?: string
  source?: string
  reviewReason?: string
}

export interface AttendanceResponse {
  semester: string
  from: string
  to: string
  summaryByCourse: CourseSummary[]
  items: AttendanceItem[]
}

export interface CheckInResponse {
  result: string
  status: string
  message: string
  course?: {
    code: string
    name: string
  }
  room?: string
  scannedAt?: string
}

export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
    readonly code: string,
  ) {
    super(message)
    this.name = 'ApiError'
  }
}

const configuredOrigin = import.meta.env.VITE_METHICS_WEB_ORIGIN || 'https://dash.algorithmics.web.id'
const apiOrigin = new URL(configuredOrigin).origin
const apiPrefix = '/api/mobile/v1'

if (new URL(apiOrigin).protocol !== 'https:' && !['localhost', '127.0.0.1'].includes(new URL(apiOrigin).hostname)) {
  throw new Error('VITE_METHICS_WEB_ORIGIN harus menggunakan HTTPS.')
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function requiredRecord(value: unknown, label: string): Record<string, unknown> {
  if (!isRecord(value)) throw new Error(`Respons server tidak valid: ${label} harus berupa objek.`)
  return value
}

function requiredString(record: Record<string, unknown>, key: string, label = key): string {
  const value = record[key]
  if (typeof value !== 'string') throw new Error(`Respons server tidak valid: ${label} tidak tersedia.`)
  return value
}

function optionalString(record: Record<string, unknown>, key: string): string | undefined {
  const value = record[key]
  if (value === undefined || value === null) return undefined
  if (typeof value !== 'string') throw new Error(`Respons server tidak valid: ${key} harus berupa teks.`)
  return value
}

function requiredNumber(record: Record<string, unknown>, key: string): number {
  const value = record[key]
  if (typeof value !== 'number' || !Number.isFinite(value)) {
    throw new Error(`Respons server tidak valid: ${key} tidak tersedia.`)
  }
  return value
}

function requiredArray(value: unknown, label: string): unknown[] {
  if (!Array.isArray(value)) throw new Error(`Respons server tidak valid: ${label} harus berupa daftar.`)
  return value
}

function parseScheduleItem(value: unknown): ScheduleItem {
  const item = requiredRecord(value, 'jadwal')
  return {
    date: requiredString(item, 'date'),
    scheduleId: requiredString(item, 'scheduleId'),
    courseCode: requiredString(item, 'courseCode'),
    courseName: requiredString(item, 'courseName'),
    classId: requiredString(item, 'classId'),
    room: requiredString(item, 'room'),
    lecturer: requiredString(item, 'lecturer'),
    dayOfWeek: requiredNumber(item, 'dayOfWeek'),
    startTime: requiredString(item, 'startTime'),
    endTime: requiredString(item, 'endTime'),
    status: requiredString(item, 'status'),
    deviceId: requiredString(item, 'deviceId'),
  }
}

function parseSemesterSummary(value: unknown): SemesterSummary {
  const summary = requiredRecord(value, 'semesterSummary')
  return {
    hadir: requiredNumber(summary, 'hadir'),
    terlambat: requiredNumber(summary, 'terlambat'),
    tidakHadir: requiredNumber(summary, 'tidakHadir'),
    total: requiredNumber(summary, 'total'),
    attendanceRate: requiredNumber(summary, 'attendanceRate'),
  }
}

async function requestJson(
  path: string,
  token?: string,
  body?: BodyInit,
  timeoutMs = 15_000,
  method?: 'GET' | 'POST' | 'DELETE',
): Promise<unknown> {
  const headers = new Headers({ Accept: 'application/json' })
  if (token) headers.set('Authorization', `Bearer ${token}`)
  if (body && !(body instanceof FormData)) headers.set('Content-Type', 'application/json')
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), timeoutMs)

  try {
    const response = await fetch(new URL(`${apiPrefix}${path}`, apiOrigin), {
      method: method ?? (body ? 'POST' : 'GET'),
      headers,
      body,
      credentials: 'omit',
      cache: 'no-store',
      mode: 'cors',
      signal: controller.signal,
    })
    const text = await response.text()
    let payload: unknown
    try {
      payload = text ? JSON.parse(text) as unknown : null
    } catch {
      throw new ApiError(`Server mengirim respons yang tidak dapat dibaca (HTTP ${response.status}).`, response.status, 'invalid_response')
    }

    if (!response.ok) {
      const error = isRecord(payload) && isRecord(payload.error) ? payload.error : undefined
      const message = error && typeof error.message === 'string'
        ? error.message
        : `Permintaan gagal (HTTP ${response.status}).`
      const code = error && typeof error.code === 'string' ? error.code : 'request_failed'
      throw new ApiError(message, response.status, code)
    }
    return payload
  } catch (error) {
    if (error instanceof ApiError) throw error
    if (error instanceof DOMException && error.name === 'AbortError') {
      throw new ApiError('Permintaan ke server melewati batas waktu. Coba lagi.', 0, 'timeout')
    }
    if (error instanceof TypeError) {
      throw new ApiError('Tidak dapat terhubung ke server. Periksa jaringan dan konfigurasi CORS backend.', 0, 'network_error')
    }
    throw error
  } finally {
    clearTimeout(timer)
  }
}

function jsonBody(value: unknown): string {
  return JSON.stringify(value)
}

export async function loginMobile(nim: string, password: string): Promise<{ session: MobileSession; student: { id: string; nim: string; name: string } }> {
  const payload = requiredRecord(await requestJson('/auth/login', undefined, jsonBody({ nim, password })), 'login')
  const student = requiredRecord(payload.student, 'student')
  const tokenType = requiredString(payload, 'tokenType')
  const session = {
    accessToken: requiredString(payload, 'accessToken'),
    expiresAt: requiredString(payload, 'expiresAt'),
  }
  if (tokenType !== 'Bearer' || !session.accessToken || !Number.isFinite(Date.parse(session.expiresAt))) {
    throw new Error('Respons login server tidak valid.')
  }
  return {
    session,
    student: {
      id: requiredString(student, 'id'),
      nim: requiredString(student, 'nim'),
      name: requiredString(student, 'name'),
    },
  }
}

export async function logoutMobile(token: string): Promise<void> {
  const payload = requiredRecord(await requestJson('/auth/logout', token, jsonBody({})), 'logout')
  if (payload.loggedOut !== true) throw new Error('Server belum mengonfirmasi logout.')
}

export async function getMobileProfile(token: string): Promise<StudentProfile> {
  const payload = requiredRecord(await requestJson('/me', token), 'profil')
  const studentClass = requiredRecord(payload.class, 'class')
  return {
    id: requiredString(payload, 'id'),
    nim: requiredString(payload, 'nim'),
    name: requiredString(payload, 'name'),
    program: requiredString(payload, 'program'),
    hasPhoto: payload.hasPhoto === true,
    class: {
      id: requiredString(studentClass, 'id'),
      name: requiredString(studentClass, 'name'),
    },
  }
}

export async function getMobileProfilePhoto(token: string): Promise<Blob> {
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), 15_000)
  try {
    const response = await fetch(new URL(`${apiPrefix}/me/photo`, apiOrigin), {
      headers: { Accept: 'image/jpeg, image/png', Authorization: `Bearer ${token}` },
      credentials: 'omit',
      cache: 'no-store',
      mode: 'cors',
      signal: controller.signal,
    })
    if (!response.ok) {
      const text = await response.text()
      let payload: unknown
      try {
        payload = text ? JSON.parse(text) as unknown : null
      } catch {
        throw new ApiError(`Server mengirim respons yang tidak dapat dibaca (HTTP ${response.status}).`, response.status, 'invalid_response')
      }
      const error = isRecord(payload) && isRecord(payload.error) ? payload.error : undefined
      throw new ApiError(
        error && typeof error.message === 'string' ? error.message : `Permintaan gagal (HTTP ${response.status}).`,
        response.status,
        error && typeof error.code === 'string' ? error.code : 'request_failed',
      )
    }
    const photo = await response.blob()
    if (photo.size === 0 || !['image/jpeg', 'image/png'].includes(photo.type)) {
      throw new ApiError('Respons foto profil dari server tidak valid.', response.status, 'invalid_response')
    }
    return photo
  } catch (error) {
    if (error instanceof ApiError) throw error
    if (error instanceof DOMException && error.name === 'AbortError') {
      throw new ApiError('Permintaan foto profil melewati batas waktu. Coba lagi.', 0, 'timeout')
    }
    if (error instanceof TypeError) {
      throw new ApiError('Foto profil tidak dapat dimuat. Periksa jaringan dan konfigurasi CORS backend.', 0, 'network_error')
    }
    throw error
  } finally {
    clearTimeout(timer)
  }
}

export async function uploadMobileProfilePhoto(token: string, photo: Blob): Promise<boolean> {
  const form = new FormData()
  form.append('photo', photo, 'profile-photo.jpg')
  const payload = requiredRecord(await requestJson('/me/photo', token, form), 'foto profil')
  if (payload.photoUpdated !== true) throw new Error('Server belum mengonfirmasi perubahan foto profil.')
  return payload.previousPhotoRemoved === true
}

export async function deleteMobileProfilePhoto(token: string): Promise<boolean> {
  const payload = requiredRecord(await requestJson('/me/photo', token, undefined, 15_000, 'DELETE'), 'foto profil')
  if (payload.photoDeleted !== true) throw new Error('Server belum mengonfirmasi penghapusan foto profil.')
  return payload.storageCleaned === true
}

export async function getMobileHome(token: string): Promise<HomeResponse> {
  const payload = requiredRecord(await requestJson('/home', token), 'beranda')
  const nextClass = payload.nextClass === null ? null : parseScheduleItem(payload.nextClass)
  return {
    date: requiredString(payload, 'date'),
    semester: requiredString(payload, 'semester'),
    today: requiredArray(payload.today, 'today').map(parseScheduleItem),
    nextClass,
    semesterSummary: parseSemesterSummary(payload.semesterSummary),
  }
}

export async function getMobileSchedule(token: string, from: string, to: string): Promise<{ semester: string; items: ScheduleItem[] }> {
  const query = new URLSearchParams({ from, to })
  const payload = requiredRecord(await requestJson(`/schedule?${query}`, token), 'jadwal')
  return {
    semester: requiredString(payload, 'semester'),
    items: requiredArray(payload.items, 'items').map(parseScheduleItem),
  }
}

function parseAttendanceItem(value: unknown): AttendanceItem {
  const item = requiredRecord(value, 'riwayat absensi')
  return {
    ...parseScheduleItem(item),
    scannedAt: optionalString(item, 'scannedAt'),
    source: optionalString(item, 'source'),
    reviewReason: optionalString(item, 'reviewReason'),
  }
}

function parseCourseSummary(value: unknown): CourseSummary {
  const item = requiredRecord(value, 'rekap mata kuliah')
  return {
    courseCode: requiredString(item, 'courseCode'),
    courseName: requiredString(item, 'courseName'),
    hadir: requiredNumber(item, 'hadir'),
    terlambat: requiredNumber(item, 'terlambat'),
    tidakHadir: requiredNumber(item, 'tidakHadir'),
    total: requiredNumber(item, 'total'),
    attendanceRate: requiredNumber(item, 'attendanceRate'),
  }
}

export async function getMobileAttendance(token: string, status = 'Semua'): Promise<AttendanceResponse> {
  const query = status === 'Semua' ? '' : `?${new URLSearchParams({ status })}`
  const payload = requiredRecord(await requestJson(`/attendance${query}`, token), 'riwayat absensi')
  return {
    semester: requiredString(payload, 'semester'),
    from: requiredString(payload, 'from'),
    to: requiredString(payload, 'to'),
    summaryByCourse: requiredArray(payload.summaryByCourse, 'summaryByCourse').map(parseCourseSummary),
    items: requiredArray(payload.items, 'items').map(parseAttendanceItem),
  }
}

function buildCheckInForm(scheduleId: string, images: Blob[], qr?: { deviceId: string; window: string; code: string }): FormData {
  const form = new FormData()
  form.append('schedule_id', scheduleId)
  if (qr) {
    form.append('d', qr.deviceId)
    form.append('w', qr.window)
    form.append('c', qr.code)
  }
  images.forEach((image, index) => form.append('image', image, `face-${index + 1}.jpg`))
  return form
}

function parseCheckInResponse(value: unknown): CheckInResponse {
  const payload = requiredRecord(value, 'hasil absensi')
  const course = payload.course === undefined ? undefined : requiredRecord(payload.course, 'course')
  return {
    result: requiredString(payload, 'result'),
    status: requiredString(payload, 'status'),
    message: requiredString(payload, 'message'),
    course: course ? {
      code: requiredString(course, 'code'),
      name: requiredString(course, 'name'),
    } : undefined,
    room: optionalString(payload, 'room'),
    scannedAt: optionalString(payload, 'scannedAt'),
  }
}

export async function checkInWithQr(
  token: string,
  scheduleId: string,
  qr: { deviceId: string; window: string; code: string },
  images: Blob[],
): Promise<CheckInResponse> {
  return parseCheckInResponse(await requestJson(
    '/attendance/qr',
    token,
    buildCheckInForm(scheduleId, images, qr),
    70_000,
  ))
}

export async function checkInWithFace(token: string, scheduleId: string, images: Blob[]): Promise<CheckInResponse> {
  return parseCheckInResponse(await requestJson(
    '/attendance/face',
    token,
    buildCheckInForm(scheduleId, images),
    70_000,
  ))
}
