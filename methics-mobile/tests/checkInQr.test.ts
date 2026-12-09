import assert from 'node:assert/strict'
import { test } from 'node:test'
import { parseCheckInQr } from '../src/checkInQr.ts'
import { isValidStudentNim, normalizeStudentNim } from '../src/studentNim.ts'

const origin = 'https://dash.algorithmics.web.id'
const validQr = `${origin}/absen?d=ESP32-QR-A1&w=1999999999&c=0123456789abcdef`

test('accepts a signed QR URL for the configured Go check-in origin', () => {
  const url = parseCheckInQr(validQr, origin)

  assert.equal(url.origin, origin)
  assert.equal(url.pathname, '/absen')
})

test('rejects QR URLs outside the configured HTTPS origin', () => {
  assert.throws(() => parseCheckInQr(validQr.replace(origin, 'https://example.com'), origin), /QR bukan tautan/)
  assert.throws(() => parseCheckInQr(validQr.replace('https://', 'http://'), origin), /QR bukan tautan/)
})

test('rejects malformed, duplicate, or unrelated attendance parameters', () => {
  assert.throws(() => parseCheckInQr(`${origin}/absen?d=x&w=12&c=bad`, origin), /QR bukan tautan/)
  assert.throws(() => parseCheckInQr(`${validQr}&next=https://example.com`, origin), /QR bukan tautan/)
  assert.throws(() => parseCheckInQr(`${validQr}&d=another-device`, origin), /QR bukan tautan/)
  assert.throws(() => parseCheckInQr(`${origin}/other?d=x&w=12&c=0123456789abcdef`, origin), /QR bukan tautan/)
})

test('requires a clean HTTPS backend origin', () => {
  assert.throws(() => parseCheckInQr(validQr, 'http://dash.algorithmics.web.id'), /QR bukan tautan/)
  assert.throws(() => parseCheckInQr(validQr, `${origin}/absen`), /QR bukan tautan/)
})

test('accepts and normalizes NIMs supported by methics-face', () => {
  assert.equal(isValidStudentNim('D121211001'), true)
  assert.equal(isValidStudentNim('nim_2026-01.a'), true)
  assert.equal(normalizeStudentNim(' d121211001 '), 'D121211001')
})

test('rejects invalid methics-face NIM characters and lengths', () => {
  assert.equal(isValidStudentNim(''), false)
  assert.equal(isValidStudentNim('NIM WITH SPACE'), false)
  assert.equal(isValidStudentNim('D123456789012345678901'), false)
  assert.equal(isValidStudentNim('NIM/01'), false)
})
