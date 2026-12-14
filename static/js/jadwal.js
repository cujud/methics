import { refreshIcons, toast } from './lib/ui.js';

const apiBase = document.body.dataset.apiBase || '/api/v1';
const csrfToken = document.querySelector('meta[name="csrf-token"]')?.content || '';
const weekdays = ['Senin', 'Selasa', 'Rabu', 'Kamis', 'Jumat', 'Sabtu', 'Minggu'];
const boundForms = new WeakSet();
const loadedForms = new WeakSet();

async function request(path, options = {}) {
  const response = await fetch(`${apiBase}${path}`, {
    credentials: 'same-origin',
    ...options,
    headers: {
      Accept: 'application/json',
      ...(options.body ? { 'Content-Type': 'application/json' } : {}),
      ...(options.method && options.method !== 'GET' ? { 'X-CSRF-Token': csrfToken } : {}),
      ...options.headers,
    },
  });
  const payload = await response.json().catch(() => null);
  if (!response.ok) {
    throw new Error(payload?.error?.message || 'Permintaan tidak berhasil. Periksa koneksi lalu coba lagi.');
  }
  return payload;
}

function option(label, value) {
  const element = document.createElement('option');
  element.value = value;
  element.textContent = label;
  return element;
}

function populateCourseOptions(select, courses, selectedCode = '') {
  select.replaceChildren(option('Pilih mata kuliah', ''));
  courses.forEach((course) => select.append(option(`${course.name} (${course.code})`, course.code)));
  select.value = selectedCode;
}

function nextOccurrence(dayOfWeek) {
  const today = new Date();
  const delta = (dayOfWeek - (today.getDay() || 7) + 7) % 7 || 7;
  today.setDate(today.getDate() + delta);
  return `${today.getFullYear()}-${String(today.getMonth() + 1).padStart(2, '0')}-${String(today.getDate()).padStart(2, '0')}`;
}

function rescheduleForm(schedule, rows) {
  const details = document.createElement('details');
  details.className = 'schedule-reschedule';
  const summary = document.createElement('summary');
  summary.textContent = 'Ubah tanggal pertemuan';
  const fields = document.createElement('div');
  fields.className = 'schedule-reschedule-fields';
  const originalDate = document.createElement('input');
  originalDate.type = 'date';
  originalDate.required = true;
  originalDate.value = nextOccurrence(schedule.dayOfWeek);
  const newDate = document.createElement('input');
  newDate.type = 'date';
  newDate.required = true;
  const reason = document.createElement('input');
  reason.type = 'text';
  reason.maxLength = 300;
  reason.placeholder = 'Alasan penundaan';
  reason.required = true;
  const submit = document.createElement('button');
  submit.className = 'button';
  submit.type = 'button';
  submit.textContent = 'Simpan tanggal baru';
  submit.addEventListener('click', async () => {
    submit.disabled = true;
    try {
      await request(`/schedules/${encodeURIComponent(schedule.id)}/reschedule`, {
        method: 'POST',
        body: JSON.stringify({
          originalDate: originalDate.value,
          newDate: newDate.value,
          reason: reason.value.trim(),
        }),
      });
      toast('Tanggal pertemuan berhasil diubah.');
      await loadSchedules(rows);
      details.open = false;
    } catch (error) {
      toast(error.message || 'Tanggal pertemuan tidak dapat diubah. Coba lagi.', true);
    } finally {
      submit.disabled = false;
    }
  });
  fields.append(
    labeledInput('Tanggal semula', originalDate),
    labeledInput('Tanggal pengganti', newDate),
    labeledInput('Alasan', reason),
    submit,
  );
  details.append(summary, fields);
  return details;
}

function labeledInput(label, input) {
  const wrapper = document.createElement('label');
  wrapper.className = 'field';
  wrapper.append(label, input);
  return wrapper;
}

function scheduleRow(schedule, rows) {
  const row = document.createElement('tr');
  const values = [
    `${schedule.name} (${schedule.courseCode})`,
    schedule.classId,
    `${weekdays[schedule.dayOfWeek - 1] || '-'} · ${schedule.startTime}–${schedule.endTime} · ${schedule.semester}`,
    `${schedule.room}${schedule.deviceId ? ` · ${schedule.deviceId}` : ''}`,
    schedule.lecturer,
  ];
  values.forEach((value) => {
    const cell = document.createElement('td');
    cell.textContent = value || '-';
    row.append(cell);
  });
  const actions = document.createElement('td');
  actions.className = 'schedule-actions';
  actions.append(rescheduleForm(schedule, rows));
  const remove = document.createElement('button');
  remove.className = 'button danger';
  remove.type = 'button';
  remove.textContent = 'Nonaktifkan';
  remove.addEventListener('click', async () => {
    if (!window.confirm(`Nonaktifkan jadwal ${schedule.name} untuk kelas ${schedule.classId}?`)) return;
    remove.disabled = true;
    try {
      await request(`/schedules/${encodeURIComponent(schedule.id)}`, { method: 'DELETE' });
      toast('Jadwal dinonaktifkan.');
      await loadSchedules(rows);
    } catch (error) {
      toast(error.message || 'Jadwal tidak dapat dinonaktifkan. Coba lagi.', true);
      remove.disabled = false;
    }
  });
  actions.append(remove);
  row.append(actions);
  return row;
}

function courseCatalogRow(course, rows, courseSelect) {
  const row = document.createElement('tr');
  for (const value of [course.code, course.name]) {
    const cell = document.createElement('td');
    cell.textContent = value;
    row.append(cell);
  }
  const actions = document.createElement('td');
  const remove = document.createElement('button');
  remove.className = 'button danger';
  remove.type = 'button';
  remove.textContent = 'Hapus';
  remove.addEventListener('click', async () => {
    if (!window.confirm(`Hapus mata kuliah ${course.name} (${course.code})? Mata kuliah yang sudah dipakai jadwal tidak dapat dihapus.`)) return;
    remove.disabled = true;
    try {
      await request(`/courses/${encodeURIComponent(course.id)}`, { method: 'DELETE' });
      row.remove();
      const optionToRemove = [...courseSelect.options].find((item) => item.value === course.code);
      if (optionToRemove) optionToRemove.remove();
      if (courseSelect.value === course.code) courseSelect.value = '';
      if (rows.children.length === 0) {
        const empty = document.createElement('tr');
        const cell = document.createElement('td');
        cell.colSpan = 3;
        cell.textContent = 'Belum ada mata kuliah.';
        empty.append(cell);
        rows.append(empty);
      }
      toast('Mata kuliah berhasil dihapus.');
    } catch (error) {
      toast(error.message || 'Mata kuliah tidak dapat dihapus. Coba lagi.', true);
      remove.disabled = false;
    }
  });
  actions.append(remove);
  row.append(actions);
  return row;
}

async function loadSchedules(rows) {
  try {
    const result = await request('/schedules');
    rows.replaceChildren();
    if (!result.schedules?.length) {
      const empty = document.createElement('tr');
      const cell = document.createElement('td');
      cell.colSpan = 6;
      cell.textContent = 'Belum ada jadwal aktif.';
      empty.append(cell);
      rows.append(empty);
    } else {
      result.schedules.forEach((schedule) => rows.append(scheduleRow(schedule, rows)));
    }
    refreshIcons();
  } catch (error) {
    rows.replaceChildren();
    const failed = document.createElement('tr');
    const cell = document.createElement('td');
    cell.colSpan = 6;
    cell.textContent = error.message || 'Jadwal tidak dapat dimuat. Periksa koneksi lalu coba lagi.';
    failed.append(cell);
    rows.append(failed);
  }
}

async function loadPageData(form, rows, status, activeSemesterStatus) {
  try {
    const [courses, classes, semester] = await Promise.all([
      request('/courses'),
      request('/classes'),
      request('/academic/semester'),
    ]);
    const courseSelect = form.querySelector('#courseCode');
    populateCourseOptions(courseSelect, courses);
    const courseRows = document.querySelector('#courseCatalogRows');
    if (courseRows) {
      courseRows.replaceChildren();
      if (courses.length === 0) {
        const empty = document.createElement('tr');
        const cell = document.createElement('td');
        cell.colSpan = 3;
        cell.textContent = 'Belum ada mata kuliah.';
        empty.append(cell);
        courseRows.append(empty);
      } else {
        courses.forEach((course) => courseRows.append(courseCatalogRow(course, courseRows, courseSelect)));
      }
    }

    const classSelect = form.querySelector('#scheduleClassId');
    classSelect.replaceChildren(option('Pilih kelas', ''));
    classes.classes.forEach((item) => classSelect.append(option(`${item.id} · ${item.name}`, item.id)));

    const semesterInput = form.querySelector('#scheduleSemester');
    if (semester.semester) {
      semesterInput.value = semester.semester;
      const activeSemesterName = document.querySelector('#activeSemesterName');
      const activeSemesterStart = document.querySelector('#activeSemesterStart');
      const activeSemesterEnd = document.querySelector('#activeSemesterEnd');
      if (activeSemesterName) activeSemesterName.value = semester.semester;
      if (activeSemesterStart) activeSemesterStart.value = semester.startDate;
      if (activeSemesterEnd) activeSemesterEnd.value = semester.endDate;
      activeSemesterStatus.textContent = `Semester aktif: ${semester.semester} (${semester.startDate} – ${semester.endDate}). Pastikan nama semester pada jadwal sama.`;
    } else {
      activeSemesterStatus.textContent = 'Semester aktif belum diatur. Hubungi administrator agar jadwal dapat ditampilkan di aplikasi mahasiswa.';
    }
    const lecturerInput = form.querySelector('#scheduleLecturer');
    if (document.body.dataset.role === 'dosen') {
      lecturerInput.value = document.body.dataset.userName || '';
      lecturerInput.readOnly = true;
    }
    status.textContent = 'Mahasiswa dapat melihat jadwal mata kuliah sesuai kelasnya di aplikasi.';
    await loadSchedules(rows);
  } catch (error) {
    status.textContent = error.message || 'Data jadwal tidak dapat dimuat. Periksa koneksi lalu coba lagi.';
    toast(status.textContent, true);
  }
}

function bindFormHandlers(form, rows, activeSemesterForm, activeSemesterStatus, courseCatalogForm, courseCatalogStatus) {
  courseCatalogForm?.addEventListener('submit', async (event) => {
    event.preventDefault();
    const submit = courseCatalogForm.querySelector('button[type="submit"]');
    submit.disabled = true;
    courseCatalogStatus.textContent = '';
    try {
      const values = new FormData(courseCatalogForm);
      const course = await request('/courses', {
        method: 'POST',
        body: JSON.stringify({
          code: values.get('code'),
          name: values.get('name'),
        }),
      });
      const courseSelect = form.querySelector('#courseCode');
      courseSelect.add(option(`${course.name} (${course.code})`, course.code));
      courseSelect.value = course.code;
      const courseRows = document.querySelector('#courseCatalogRows');
      if (courseRows?.querySelector('td[colspan="3"]')) courseRows.replaceChildren();
      courseRows?.append(courseCatalogRow(course, courseRows, courseSelect));
      courseCatalogForm.reset();
      courseCatalogStatus.textContent = `Mata kuliah ${course.name} (${course.code}) berhasil ditambahkan.`;
      toast('Mata kuliah berhasil ditambahkan.');
    } catch (error) {
      courseCatalogStatus.textContent = error.message || 'Mata kuliah tidak dapat ditambahkan. Periksa isian lalu coba lagi.';
      toast(courseCatalogStatus.textContent, true);
    } finally {
      submit.disabled = false;
    }
  });

  activeSemesterForm?.addEventListener('submit', async (event) => {
    event.preventDefault();
    const submit = activeSemesterForm.querySelector('button[type="submit"]');
    submit.disabled = true;
    try {
      const values = new FormData(activeSemesterForm);
      const semester = await request('/academic/semester', {
        method: 'PUT',
        body: JSON.stringify({
          semester: values.get('semester'),
          startDate: values.get('startDate'),
          endDate: values.get('endDate'),
        }),
      });
      form.querySelector('#scheduleSemester').value = semester.semester;
      activeSemesterStatus.textContent = `Semester aktif: ${semester.semester} (${semester.startDate} – ${semester.endDate}). Pastikan nama semester pada jadwal sama.`;
      toast('Semester aktif berhasil disimpan.');
    } catch (error) {
      toast(error.message || 'Semester aktif tidak dapat disimpan. Periksa tanggal lalu coba lagi.', true);
    } finally {
      submit.disabled = false;
    }
  });

  form.addEventListener('submit', async (event) => {
    event.preventDefault();
    const submit = form.querySelector('button[type="submit"]');
    submit.disabled = true;
    try {
      const values = new FormData(form);
      await request('/schedules', {
        method: 'POST',
        body: JSON.stringify({
          courseCode: values.get('courseCode'),
          classId: values.get('classId'),
          room: values.get('room'),
          lecturer: values.get('lecturer'),
          dayOfWeek: Number(values.get('dayOfWeek')),
          startTime: values.get('startTime'),
          endTime: values.get('endTime'),
          semester: values.get('semester'),
          deviceId: values.get('deviceId'),
        }),
      });
      toast('Jadwal mata kuliah berhasil dibuat.');
      await loadSchedules(rows);
    } catch (error) {
      toast(error.message || 'Jadwal tidak dapat disimpan. Periksa isian lalu coba lagi.', true);
    } finally {
      submit.disabled = false;
    }
  });
}

export function initializeCourseSchedulePage(refresh = false) {
  const form = document.querySelector('#courseScheduleForm');
  const rows = document.querySelector('#courseScheduleRows');
  const status = document.querySelector('#courseScheduleStatus');
  const activeSemesterStatus = document.querySelector('#activeSemesterStatus');
  if (!form || !rows || !status || !activeSemesterStatus) return;

  if (!refresh && loadedForms.has(form)) return;
  loadedForms.add(form);
  if (!boundForms.has(form)) {
    boundForms.add(form);
    bindFormHandlers(
      form,
      rows,
      document.querySelector('#activeSemesterForm'),
      activeSemesterStatus,
      document.querySelector('#courseCatalogForm'),
      document.querySelector('#courseCatalogStatus'),
    );
  }
  void loadPageData(form, rows, status, activeSemesterStatus);
}
