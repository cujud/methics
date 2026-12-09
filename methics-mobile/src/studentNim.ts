const studentNimPattern = /^[A-Za-z0-9._-]{1,20}$/

export function normalizeStudentNim(value: string): string {
  return value.trim().toUpperCase()
}

export function isValidStudentNim(value: string): boolean {
  return studentNimPattern.test(value)
}
