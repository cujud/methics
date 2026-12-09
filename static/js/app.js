// Entry point frontend; initialize page behavior after full loads and htmx swaps.
import { refreshIcons, toast } from './lib/ui.js';
import { initializeCourseSchedulePage } from './jadwal.js?v=20261210-htmx-lifecycle';
import './profile.js';

refreshIcons();
initializeCourseSchedulePage();

let studentCreationRefreshPending = false;
let studentDialogGeneration = 0;
let faceCameraStream = null;
let faceCameraNim = '';
let faceCameraEnrollURL = '';
let faceRecordedVideo = null;
let facePreviewFile = null;
let faceMediaRecorder = null;
let faceRecordingChunks = [];
let faceRecordingTimer = null;
let faceCameraGeneration = 0;
let faceRecordingPending = false;
let faceEnrollmentPending = false;

let faceCameraDialog = null;
let faceCameraVideo = null;
let faceCameraStatus = null;
let faceCameraSelect = null;
let faceCapturePreview = null;
let faceCaptureButton = null;
let faceCaptureButtonLabel = null;
let faceUndoCapture = null;
let faceSubmitEnrollment = null;

function updateFaceCameraControls() {
  if (!faceCaptureButton || !faceUndoCapture || !faceSubmitEnrollment) return;
  const cameraReady = Boolean(faceCameraStream);
  faceCaptureButton.disabled = !cameraReady || faceEnrollmentPending || faceRecordingPending;
  faceUndoCapture.disabled = faceEnrollmentPending || faceRecordingPending || !faceRecordedVideo;
  faceSubmitEnrollment.disabled = faceEnrollmentPending || faceRecordingPending || !faceRecordedVideo;
  faceCameraSelect.disabled = faceEnrollmentPending || faceRecordingPending || faceCameraSelect.options.length < 2;
  if (faceCaptureButtonLabel) {
    faceCaptureButtonLabel.textContent = faceRecordingPending
      ? 'Merekam...'
      : faceRecordedVideo
        ? 'Rekam ulang video'
        : 'Rekam video 10 detik';
  }
  faceCameraDialog?.querySelectorAll('[data-face-camera-close]').forEach((button) => {
    button.disabled = faceEnrollmentPending;
  });
}

function clearFaceCaptures() {
  if (faceRecordingTimer) window.clearTimeout(faceRecordingTimer);
  faceRecordingTimer = null;
  if (faceMediaRecorder?.state === 'recording') {
    faceMediaRecorder.onstop = null;
    faceMediaRecorder.stop();
  }
  faceMediaRecorder = null;
  faceRecordingChunks = [];
  faceRecordingPending = false;
  faceRecordedVideo = null;
  facePreviewFile = null;
  faceCapturePreview?.querySelectorAll('[data-preview-url]').forEach((preview) => {
    URL.revokeObjectURL(preview.dataset.previewUrl);
  });
  if (faceCapturePreview) faceCapturePreview.replaceChildren();
  updateFaceCameraControls();
}

function stopFaceCamera() {
  faceCameraGeneration += 1;
  clearFaceCaptures();
  faceCameraStream?.getTracks().forEach((track) => track.stop());
  faceCameraStream = null;
  if (faceCameraVideo) faceCameraVideo.srcObject = null;
  faceCameraNim = '';
  faceCameraEnrollURL = '';
  faceEnrollmentPending = false;
  if (faceCameraStatus) faceCameraStatus.textContent = 'Izinkan akses kamera untuk memulai.';
}

function faceCameraErrorMessage(error) {
  if (!window.isSecureContext || !navigator.mediaDevices?.getUserMedia) {
    return 'Browser tidak mengizinkan kamera pada alamat ini. Pastikan memakai HTTPS dengan sertifikat valid (localhost hanya untuk perangkat lokal).';
  }
  const policy = document.permissionsPolicy || document.featurePolicy;
  if (policy?.allowsFeature && !policy.allowsFeature('camera')) {
    return 'Kebijakan Permissions-Policy pada server atau proxy memblokir kamera untuk website ini.';
  }
  if (error.name === 'NotAllowedError' || error.name === 'SecurityError') {
    return 'Izin kamera ditolak atau diblokir. Izinkan kamera untuk origin website ini pada pengaturan browser, lalu periksa juga izin kamera di sistem operasi.';
  }
  if (error.name === 'NotFoundError' || error.name === 'OverconstrainedError') {
    return 'Tidak ditemukan kamera yang dapat digunakan pada perangkat ini.';
  }
  if (error.name === 'NotReadableError') {
    return 'Kamera sedang digunakan aplikasi lain atau diblokir sistem operasi. Tutup aplikasi tersebut lalu coba lagi.';
  }
  return error.message || 'Kamera gagal diakses.';
}

async function startFaceCamera(deviceId = '', generation = faceCameraGeneration) {
  const video = faceCameraVideo;
  if (!video || !navigator.mediaDevices?.getUserMedia) {
    throw new Error('Kamera tidak tersedia. Buka halaman melalui HTTPS atau localhost dan gunakan browser yang mendukung kamera.');
  }
  const videoConstraints = {
    width: { ideal: 1280 },
    height: { ideal: 720 },
    ...(deviceId ? { deviceId: { exact: deviceId } } : { facingMode: { ideal: 'user' } }),
  };
  const stream = await navigator.mediaDevices.getUserMedia({ audio: false, video: videoConstraints });
  if (generation !== faceCameraGeneration || !faceCameraDialog?.open) {
    stream.getTracks().forEach((track) => track.stop());
    return false;
  }
  const previousStream = faceCameraStream;
  faceCameraStream = stream;
  video.srcObject = stream;
  try {
    await video.play();
  } catch (error) {
    stream.getTracks().forEach((track) => track.stop());
    if (generation === faceCameraGeneration) {
      faceCameraStream = previousStream;
      video.srcObject = previousStream;
    }
    throw error;
  }
  if (generation !== faceCameraGeneration || !faceCameraDialog?.open) {
    stream.getTracks().forEach((track) => track.stop());
    return false;
  }
  previousStream?.getTracks().forEach((track) => track.stop());
  updateFaceCameraControls();
  return true;
}

async function loadFaceCameraOptions() {
  const devices = await navigator.mediaDevices.enumerateDevices();
  const cameras = devices.filter((device) => device.kind === 'videoinput');
  faceCameraSelect.replaceChildren();
  cameras.forEach((camera, index) => {
    const option = document.createElement('option');
    option.value = camera.deviceId;
    option.textContent = camera.label || `Kamera ${index + 1}`;
    faceCameraSelect.append(option);
  });
  const activeDeviceId = faceCameraStream?.getVideoTracks()[0]?.getSettings().deviceId;
  if (activeDeviceId) faceCameraSelect.value = activeDeviceId;
  faceCameraSelect.disabled = cameras.length < 2;
}

async function openFaceEnrollment(button) {
  const nim = button.dataset.studentNim;
  const enrollURL = button.dataset.enrollUrl;
  if (!faceCameraDialog || !enrollURL) {
    toast('Kontrol kamera enrollment tidak tersedia. Muat ulang halaman dan coba lagi.', true);
    return;
  }
  const generation = ++faceCameraGeneration;
  clearFaceCaptures();
  faceCameraNim = nim;
  faceCameraEnrollURL = enrollURL;
  document.querySelector('#faceEnrollmentStudent').textContent = `Mahasiswa NIM ${nim}`;
  faceCameraSelect.disabled = true;
  faceCameraSelect.replaceChildren(new Option('Memuat kamera...', ''));
  faceCameraStatus.textContent = 'Meminta izin akses kamera...';
  faceCameraDialog.showModal();
  if (!window.isSecureContext || !navigator.mediaDevices?.getUserMedia) {
    const message = faceCameraErrorMessage(new Error('secure context unavailable'));
    faceCameraStatus.textContent = message;
    toast(message, true);
    return;
  }

  const policy = document.permissionsPolicy || document.featurePolicy;
  if (policy?.allowsFeature && !policy.allowsFeature('camera')) {
    const message = 'Kebijakan Permissions-Policy pada server atau proxy memblokir kamera untuk website ini.';
    faceCameraStatus.textContent = message;
    toast(message, true);
    return;
  }

  try {
    const started = await startFaceCamera('', generation);
    if (!started || generation !== faceCameraGeneration) return;
    await loadFaceCameraOptions();
    if (generation !== faceCameraGeneration) return;
    faceCameraStatus.textContent = 'Kamera siap. Rekam video 10 detik dengan gerakan pose perlahan.';
  } catch (error) {
    if (generation !== faceCameraGeneration) return;
    const message = faceCameraErrorMessage(error);
    faceCameraStatus.textContent = message;
    toast(message, true);
  }
}

async function captureFacePreview(generation) {
  if (!faceCameraStream || !faceCameraVideo.videoWidth) {
    throw new Error('Kamera belum siap. Tunggu pratinjau video, lalu coba lagi.');
  }
  const scale = Math.min(1, 1280 / faceCameraVideo.videoWidth, 720 / faceCameraVideo.videoHeight);
  const canvas = document.createElement('canvas');
  canvas.width = Math.round(faceCameraVideo.videoWidth * scale);
  canvas.height = Math.round(faceCameraVideo.videoHeight * scale);
  const context = canvas.getContext('2d');
  if (!context) throw new Error('Browser gagal menyiapkan pratinjau kamera.');
  context.drawImage(faceCameraVideo, 0, 0, canvas.width, canvas.height);
  const blob = await new Promise((resolve) => canvas.toBlob(resolve, 'image/jpeg', 0.78));
  if (!blob || blob.size > 512 * 1024) throw new Error('Foto preview kamera gagal diproses.');
  if (generation !== faceCameraGeneration || !faceCameraDialog?.open) {
    throw new Error('Perekaman dibatalkan.');
  }
  return new File([blob], `${faceCameraNim}-preview.jpg`, { type: 'image/jpeg', lastModified: Date.now() });
}

function showFacePreview(file) {
  const url = URL.createObjectURL(file);
  const preview = document.createElement('div');
  preview.className = 'face-capture-item';
  preview.dataset.previewUrl = url;
  const image = document.createElement('img');
  image.src = url;
  image.alt = 'Cuplikan video enrollment';
  const label = document.createElement('span');
  label.textContent = 'Cuplikan video';
  preview.append(image, label);
  faceCapturePreview.replaceChildren(preview);
}

async function recordFaceVideo() {
  if (faceRecordingPending || faceEnrollmentPending) return;
  if (!faceCameraStream || !faceCameraVideo.videoWidth) {
    faceCameraStatus.textContent = 'Kamera belum siap. Tunggu pratinjau video, lalu coba lagi.';
    return;
  }
  if (!window.MediaRecorder) {
    faceCameraStatus.textContent = 'Browser ini tidak mendukung perekaman video. Gunakan browser terbaru.';
    return;
  }

  const generation = faceCameraGeneration;
  clearFaceCaptures();
  faceRecordingPending = true;
  updateFaceCameraControls();
  faceCameraStatus.textContent = 'Menyiapkan rekaman video...';
  try {
    const preview = await captureFacePreview(generation);
    const supportedTypes = ['video/webm;codecs=vp8', 'video/webm', 'video/mp4'];
    const mimeType = supportedTypes.find((type) => MediaRecorder.isTypeSupported(type));
    if (!mimeType) throw new Error('Browser tidak mendukung format video WebM atau MP4.');

    const recorder = new MediaRecorder(faceCameraStream, { mimeType, videoBitsPerSecond: 1000000 });
    faceMediaRecorder = recorder;
    facePreviewFile = preview;
    showFacePreview(preview);
    faceRecordingChunks = [];
    let recordingFailed = false;
    recorder.addEventListener('dataavailable', (event) => {
      if (faceMediaRecorder === recorder && event.data.size > 0) faceRecordingChunks.push(event.data);
    });
    recorder.addEventListener('error', () => {
      recordingFailed = true;
    });
    recorder.addEventListener('stop', () => {
      if (faceMediaRecorder !== recorder) return;
      if (faceRecordingTimer) window.clearTimeout(faceRecordingTimer);
      faceRecordingTimer = null;
      if (generation !== faceCameraGeneration || !faceCameraDialog?.open) return;
      faceMediaRecorder = null;
      faceRecordingPending = false;
      const blob = new Blob(faceRecordingChunks, { type: recorder.mimeType || mimeType });
      faceRecordingChunks = [];
      if (recordingFailed || blob.size === 0) {
        faceRecordedVideo = null;
        faceCameraStatus.textContent = 'Perekaman gagal. Periksa kamera lalu ulangi.';
      } else if (blob.size > 8 * 1024 * 1024) {
        faceRecordedVideo = null;
        faceCameraStatus.textContent = 'Ukuran video melebihi 8 MB. Ulangi dengan kamera atau resolusi lebih rendah.';
      } else {
        const extension = blob.type.includes('mp4') ? 'mp4' : 'webm';
        faceRecordedVideo = new File([blob], `${faceCameraNim}-enrollment.${extension}`, {
          type: blob.type || mimeType,
          lastModified: Date.now(),
        });
        faceCameraStatus.textContent = 'Video 10 detik siap dikirim. Pastikan wajah terlihat sejak awal rekaman.';
      }
      updateFaceCameraControls();
    });
    recorder.start(250);
    faceCameraStatus.textContent = 'Merekam 10 detik. Hadapkan wajah ke kamera, lalu perlahan ubah pose.';
    faceRecordingTimer = window.setTimeout(() => {
      if (recorder.state === 'recording') recorder.stop();
    }, 10000);
  } catch (error) {
    faceRecordingPending = false;
    faceMediaRecorder = null;
    if (generation === faceCameraGeneration) {
      faceCameraStatus.textContent = error.message || 'Video gagal direkam.';
      toast(faceCameraStatus.textContent, true);
    }
    updateFaceCameraControls();
  }
}

function dispatchResponseTriggers(response) {
  const header = response.headers.get('HX-Trigger');
  if (!header) return {};
  const triggers = JSON.parse(header);
  Object.entries(triggers).forEach(([name, detail]) => {
    htmx.trigger(document.body, name, detail === true ? {} : detail);
  });
  return triggers;
}

function refreshStudentRoster(filters, rosterRegion, markerHeader) {
  let cleanup;
  const settled = new Promise((resolve, reject) => {
    const finish = (callback, value) => {
      cleanup?.();
      callback(value);
    };
    const matchesRequest = (event) =>
      event.detail?.target === rosterRegion &&
      event.detail?.requestConfig?.headers?.[markerHeader] === 'true';
    const onSettle = (event) => {
      if (matchesRequest(event)) finish(resolve);
    };
    const onError = (event) => {
      if (matchesRequest(event)) finish(reject, new Error('Roster request failed'));
    };
    const timer = window.setTimeout(() => finish(reject, new Error('Roster request timed out')), 30000);
    cleanup = () => {
      window.clearTimeout(timer);
      document.body.removeEventListener('htmx:afterSettle', onSettle);
      document.body.removeEventListener('htmx:responseError', onError);
      document.body.removeEventListener('htmx:sendError', onError);
      document.body.removeEventListener('htmx:timeout', onError);
    };
    document.body.addEventListener('htmx:afterSettle', onSettle);
    document.body.addEventListener('htmx:responseError', onError);
    document.body.addEventListener('htmx:sendError', onError);
    document.body.addEventListener('htmx:timeout', onError);
  });

  const request = window.htmx.ajax('GET', '/partials/mahasiswa', {
    source: filters,
    target: rosterRegion,
    swap: 'innerHTML',
    headers: { [markerHeader]: 'true' },
    timeout: 25000,
  });
  return Promise.all([request, settled]);
}

async function submitFaceEnrollment() {
  if (faceEnrollmentPending || faceRecordingPending || !faceCameraEnrollURL || !faceRecordedVideo) return;
  const filters = document.querySelector('#studentFilters');
  const rosterRegion = document.querySelector('#rosterRegion');
  if (!filters || !rosterRegion || !window.htmx) {
    toast('Roster tidak tersedia. Muat ulang halaman sebelum mengirim enrollment.', true);
    return;
  }

  const query = new URLSearchParams(new FormData(filters));
  const url = new URL(faceCameraEnrollURL, window.location.origin);
  url.search = query.toString();
  const csrfToken = document.querySelector('meta[name="csrf-token"]')?.content;
  const sendEnrollment = (confirmTwinOf = '') => {
    const formData = new FormData();
    formData.append('video', faceRecordedVideo, faceRecordedVideo.name);
    if (facePreviewFile) formData.append('preview', facePreviewFile, facePreviewFile.name);
    if (confirmTwinOf) formData.append('confirm_twin_of', confirmTwinOf);
    return fetch(url, {
      method: 'POST',
      body: formData,
      credentials: 'same-origin',
      headers: {
        'HX-Request': 'true',
        ...(csrfToken ? { 'X-CSRF-Token': csrfToken } : {}),
      },
    });
  };
  faceEnrollmentPending = true;
  updateFaceCameraControls();
  faceCameraStatus.textContent = `Mengirim video enrollment untuk NIM ${faceCameraNim}...`;
  try {
    let response = await sendEnrollment();
    if (response.status === 401) {
      window.location.assign('/login');
      return;
    }
    let triggers = dispatchResponseTriggers(response);
    const conflictNim = triggers.toast?.conflictNim;
    if (
      triggers.toast?.possibleDuplicate &&
      conflictNim &&
      window.confirm(`methics-face mendeteksi wajah mirip dengan NIM ${conflictNim}. Apakah Anda memastikan mahasiswa ini kembar dan merupakan orang yang berbeda?`)
    ) {
      faceCameraStatus.textContent = `Mengonfirmasi pendaftaran kembar dengan NIM ${conflictNim}...`;
      response = await sendEnrollment(conflictNim);
      if (response.status === 401) {
        window.location.assign('/login');
        return;
      }
      triggers = dispatchResponseTriggers(response);
    }
    if (!response.ok) {
      throw new Error(`Server menolak enrollment (HTTP ${response.status}).`);
    }

    const enrollmentError = Boolean(triggers.toast?.error);
    try {
      await refreshStudentRoster(filters, rosterRegion, 'X-Student-Enrollment-Refresh');
    } catch {
      if (!enrollmentError) {
        faceCameraDialog.close();
        toast('Enrollment sudah dikirim, tetapi roster gagal diperbarui. Muat ulang halaman untuk memastikan statusnya.', true);
        return;
      }
    }

    if (!enrollmentError) faceCameraDialog.close();
    else faceCameraStatus.textContent = 'Enrollment gagal. Periksa notifikasi, lalu rekam ulang atau kirim kembali.';
  } catch (error) {
    const message = error.message || 'Koneksi terputus saat mengirim enrollment.';
    faceCameraStatus.textContent = `${message} Video tetap tersimpan; Anda dapat mencoba kembali.`;
    toast(message, true);
  } finally {
    faceEnrollmentPending = false;
    updateFaceCameraControls();
  }
}

// Integrasi htmx: matikan eval (kompatibel dengan CSP script-src 'self'),
// sisipkan token CSRF pada setiap request htmx, dan segarkan ikon Lucide
// setelah fragment HTML ditukar.
const htmx = window.htmx;
if (htmx) {
  htmx.config.allowEval = false;
  document.body.addEventListener('htmx:configRequest', (event) => {
    const csrfToken = document.querySelector('meta[name="csrf-token"]')?.content;
    if (csrfToken) event.detail.headers['X-CSRF-Token'] = csrfToken;
  });
  document.body.addEventListener('htmx:beforeRequest', (event) => {
    const request = event.detail;
    const isStudentCreatedRefresh =
      request.requestConfig?.headers?.['X-Student-Created-Refresh'] === 'true';
    if (studentCreationRefreshPending &&
        request.elt === document.querySelector('#studentFilters') &&
        !isStudentCreatedRefresh) {
      event.preventDefault();
    }
  });

  document.body.addEventListener('htmx:responseError', (event) => {
    if (event.detail.xhr.status === 401) window.location.assign('/login');
  });
  const syncActiveNavigation = () => {
    const currentPath = window.location.pathname;
    document.querySelectorAll('.sidebar > .nav-list .nav-link').forEach((link) => {
      const active = link.pathname === currentPath && link.hash === '';
      link.classList.toggle('active', active);
      if (active) link.setAttribute('aria-current', 'page');
      else link.removeAttribute('aria-current');
    });
  };
  const initializeSwappedPage = (refreshSchedule = false) => {
    const main = document.querySelector('#main-content');
    if (!main) return;
    document.body.dataset.page = main.dataset.page ?? document.body.dataset.page;
    initializeFaceEnrollmentControls();
    initializeCourseSchedulePage(refreshSchedule);
  };
  document.body.addEventListener('htmx:afterSwap', () => {
    refreshIcons();
    syncActiveNavigation();
    initializeSwappedPage();
  });
  document.body.addEventListener('htmx:load', (event) => {
    const main = document.querySelector('#main-content');
    const loadedElement = event.detail?.elt;
    if (main && loadedElement && (loadedElement === main || main.contains(loadedElement))) {
      initializeSwappedPage();
      refreshIcons();
      syncActiveNavigation();
    }
  });
  document.body.addEventListener('htmx:historyRestore', () => {
    syncActiveNavigation();
    initializeSwappedPage(true);
  });
}

// Event yang dipancarkan server lewat header HX-Trigger.
document.body.addEventListener('toast', (event) => {
  toast(event.detail?.message ?? '', Boolean(event.detail?.error));
});
document.body.addEventListener('student-created', async (event) => {
  const filters = document.querySelector('#studentFilters');
  const rosterRegion = document.querySelector('#rosterRegion');
  const dialog = document.querySelector('#studentDialog');
  const dialogGeneration = studentDialogGeneration;
  const form = document.querySelector('#studentForm');
  studentCreationRefreshPending = true;
  if (!filters || !rosterRegion || !dialog || !window.htmx) {
    studentCreationRefreshPending = false;
    toast('Mahasiswa tersimpan, tetapi roster tidak dapat dimuat ulang. Muat ulang halaman sebelum enrollment.', true);
    if (studentDialogGeneration === dialogGeneration && dialog?.open) dialog.close();
    return;
  }

  form?.querySelector('[type="submit"]')?.setAttribute('disabled', '');
  const search = filters.querySelector('[name="q"]');
  const classFilter = filters.querySelector('[name="class"]');
  if (search) search.value = '';
  if (classFilter) classFilter.value = 'all';

  const path = '/partials/mahasiswa';
  const refreshHeader = 'X-Student-Created-Refresh';
  let cleanup;
  const rosterSettled = new Promise((resolve, reject) => {
    const finish = (callback, value) => {
      cleanup?.();
      callback(value);
    };
    const onSettle = (settleEvent) => {
      if (settleEvent.detail?.target === rosterRegion &&
          settleEvent.detail?.requestConfig?.headers?.[refreshHeader] === 'true') finish(resolve);
    };
    const onError = (errorEvent) => {
      if (errorEvent.detail?.target === rosterRegion &&
          errorEvent.detail?.requestConfig?.headers?.[refreshHeader] === 'true') {
        finish(reject, new Error('Roster request failed'));
      }
    };
    const timer = window.setTimeout(() => finish(reject, new Error('Roster request timed out')), 30000);
    cleanup = () => {
      window.clearTimeout(timer);
      document.body.removeEventListener('htmx:afterSettle', onSettle);
      document.body.removeEventListener('htmx:responseError', onError);
      document.body.removeEventListener('htmx:sendError', onError);
      document.body.removeEventListener('htmx:timeout', onError);
    };
    document.body.addEventListener('htmx:afterSettle', onSettle);
    document.body.addEventListener('htmx:responseError', onError);
    document.body.addEventListener('htmx:sendError', onError);
    document.body.addEventListener('htmx:timeout', onError);
  });

  try {
    await Promise.all([
      window.htmx.ajax('GET', path, {
        source: filters,
        target: rosterRegion,
        swap: 'innerHTML',
        headers: { [refreshHeader]: 'true' },
        timeout: 25000,
      }),
      rosterSettled,
    ]);
    studentCreationRefreshPending = false;
    if (studentDialogGeneration === dialogGeneration && dialog.open) dialog.close();
    toast(event.detail?.message ?? 'Mahasiswa berhasil ditambahkan.');
  } catch {
    studentCreationRefreshPending = false;
    if (studentDialogGeneration === dialogGeneration && dialog.open) dialog.close();
    toast('Mahasiswa tersimpan, tetapi roster gagal dimuat ulang. Muat ulang halaman untuk memastikan mahasiswa tampil sebelum enrollment.', true);
  }
});
document.body.addEventListener('student-dialog-close', () => {
  document.querySelector('#studentDialog')?.close();
});

const boundFaceCameraDialogs = new WeakSet();

function initializeFaceEnrollmentControls() {
  const dialog = document.querySelector('#faceEnrollmentDialog');
  if (faceCameraDialog && faceCameraDialog !== dialog) stopFaceCamera();
  faceCameraDialog = dialog;
  faceCameraVideo = document.querySelector('#faceCameraVideo');
  faceCameraStatus = document.querySelector('#faceCameraStatus');
  faceCameraSelect = document.querySelector('#faceCameraSelect');
  faceCapturePreview = document.querySelector('#faceCapturePreview');
  faceCaptureButton = document.querySelector('#faceCaptureButton');
  faceCaptureButtonLabel = document.querySelector('#faceCaptureButtonLabel');
  faceUndoCapture = document.querySelector('#faceUndoCapture');
  faceSubmitEnrollment = document.querySelector('#faceSubmitEnrollment');

  if (!faceCameraDialog || boundFaceCameraDialogs.has(faceCameraDialog)) return;
  boundFaceCameraDialogs.add(faceCameraDialog);
  faceCameraDialog.addEventListener('close', stopFaceCamera);
  faceCameraDialog.querySelectorAll('[data-face-camera-close]').forEach((button) => {
    button.addEventListener('click', () => dialog.close());
  });
  faceCameraSelect.addEventListener('change', async () => {
    if (!faceCameraSelect.value) return;
    const generation = faceCameraGeneration;
    faceCameraStatus.textContent = 'Mengganti kamera...';
    try {
      const started = await startFaceCamera(faceCameraSelect.value, generation);
      if (!started || generation !== faceCameraGeneration) return;
      faceCameraStatus.textContent = 'Kamera siap. Rekam video 10 detik dengan gerakan pose perlahan.';
    } catch (error) {
      if (generation !== faceCameraGeneration) return;
      const message = error.message || 'Kamera yang dipilih gagal dibuka.';
      faceCameraStatus.textContent = message;
      faceCameraSelect.value = faceCameraStream?.getVideoTracks()[0]?.getSettings().deviceId || '';
      toast(message, true);
    }
  });
  faceCaptureButton.addEventListener('click', () => {
    recordFaceVideo().catch((error) => toast(error.message || 'Video gagal direkam.', true));
  });
  faceUndoCapture.addEventListener('click', () => {
    clearFaceCaptures();
    faceCameraStatus.textContent = 'Rekaman dihapus. Anda dapat merekam ulang video enrollment.';
    updateFaceCameraControls();
  });
  faceSubmitEnrollment.addEventListener('click', submitFaceEnrollment);
}
initializeFaceEnrollmentControls();

document.querySelector('#studentDialog')?.addEventListener('close', () => {
  studentDialogGeneration += 1;
});

document.addEventListener('click', (event) => {
  const enrollButton = event.target.closest('.face-enroll-launch');
  if (enrollButton) {
    openFaceEnrollment(enrollButton);
    return;
  }
  if (event.target.closest('#menuToggle')) {
    document.querySelector('#sidebar')?.classList.toggle('open');
    return;
  }
  if (event.target.closest('#printReport')) {
    window.print();
    return;
  }
  if (event.target.closest('#openStudentDialog')) {
    const dialog = document.querySelector('#studentDialog');
    studentDialogGeneration += 1;
    dialog?.showModal();
    const form = dialog?.querySelector('#studentForm');
    if (form) {
      form.reset();
      form.querySelectorAll('input, select, button').forEach((control) => { control.disabled = false; });
      form.querySelectorAll('.inline-alert, .field-error').forEach((notice) => notice.remove());
    }
    return;
  }
  if (event.target.closest('#closeStudentDialog, #cancelStudentDialog')) {
    document.querySelector('#studentDialog')?.close();
  }
});
