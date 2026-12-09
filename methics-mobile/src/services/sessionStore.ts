import { SecureStorage } from '@aparajita/capacitor-secure-storage'
import { Capacitor } from '@capacitor/core'
import type { MobileSession } from './methicsApi'

const storageKey = 'methics-mobile-session'

function parseSession(value: unknown): MobileSession {
  if (typeof value !== 'string') throw new Error('Data sesi tersimpan tidak valid. Silakan masuk kembali.')
  let parsed: unknown
  try {
    parsed = JSON.parse(value) as unknown
  } catch {
    throw new Error('Data sesi tersimpan rusak. Silakan masuk kembali.')
  }
  if (
    typeof parsed !== 'object'
    || parsed === null
    || !('accessToken' in parsed)
    || typeof parsed.accessToken !== 'string'
    || !parsed.accessToken
    || !('expiresAt' in parsed)
    || typeof parsed.expiresAt !== 'string'
    || !Number.isFinite(Date.parse(parsed.expiresAt))
  ) {
    throw new Error('Data sesi tersimpan tidak valid. Silakan masuk kembali.')
  }
  return { accessToken: parsed.accessToken, expiresAt: parsed.expiresAt }
}

export async function readStoredSession(): Promise<MobileSession | null> {
  const value = Capacitor.isNativePlatform()
    ? await SecureStorage.get(storageKey)
    : sessionStorage.getItem(storageKey)
  if (value === null) return null

  const session = parseSession(value)
  if (Date.parse(session.expiresAt) <= Date.now()) {
    await clearStoredSession()
    return null
  }
  return session
}

export async function storeSession(session: MobileSession, remember: boolean): Promise<void> {
  const value = JSON.stringify(session)
  if (Capacitor.isNativePlatform()) {
    if (remember) await SecureStorage.set(storageKey, value)
    else await SecureStorage.remove(storageKey)
    return
  }
  if (remember) sessionStorage.setItem(storageKey, value)
  else sessionStorage.removeItem(storageKey)
}

export async function clearStoredSession(): Promise<void> {
  if (Capacitor.isNativePlatform()) {
    await SecureStorage.remove(storageKey)
  } else {
    sessionStorage.removeItem(storageKey)
  }
}
