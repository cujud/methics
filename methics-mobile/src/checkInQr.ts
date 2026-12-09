const requiredParameters = ['d', 'w', 'c'] as const

export function parseCheckInQr(value: string, backendOrigin: string): URL {
  const trustedOrigin = new URL(backendOrigin)
  const url = new URL(value)
  const allowedParameters = new Set<string>(requiredParameters)
  const hasOnlyExpectedParameters = [...url.searchParams.keys()].every((key) => allowedParameters.has(key))
  const hasEachParameterOnce = requiredParameters.every((key) => url.searchParams.getAll(key).length === 1)
  const [deviceId, windowId, code] = requiredParameters.map((key) => url.searchParams.get(key) ?? '')

  if (
    trustedOrigin.protocol !== 'https:'
    || trustedOrigin.pathname !== '/'
    || trustedOrigin.search
    || trustedOrigin.hash
    || url.protocol !== 'https:'
    || url.origin !== trustedOrigin.origin
    || url.pathname !== '/absen'
    || url.username
    || url.password
    || url.hash
    || !hasOnlyExpectedParameters
    || !hasEachParameterOnce
    || !/^[A-Za-z0-9._-]{1,64}$/.test(deviceId)
    || !/^\d{1,15}$/.test(windowId)
    || !/^[a-f\d]{16}$/i.test(code)
  ) {
    throw new Error('QR bukan tautan absensi kampus yang valid.')
  }

  return url
}
