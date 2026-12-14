// Halaman Profil saya (/profil): unggah foto profil dan sinkron avatar sidebar.
// Diimpor app.js; memakai event delegation karena konten halaman dimuat ulang
// oleh htmx (hx-boost dan fragment /partials/profil).
import { refreshIcons, toast } from './lib/ui.js';

const OUTPUT_SIZE = 512;
const MAX_SOURCE_BYTES = 25 * 1024 * 1024;

const csrfToken = () => document.querySelector('meta[name="csrf-token"]')?.content || '';

// Samakan avatar & nama di sidebar dengan data profil terbaru di fragment.
function syncSidebar() {
  const state = document.querySelector('#profileState');
  if (!state) return;
  const avatar = document.querySelector('[data-profile-avatar]');
  const name = document.querySelector('[data-profile-name]');
  if (name && state.dataset.name) name.textContent = state.dataset.name;
  if (!avatar) return;
  const url = state.dataset.photoUrl;
  if (url) {
    const img = document.createElement('img');
    img.src = url;
    img.alt = '';
    avatar.replaceChildren(img);
  } else {
    avatar.textContent = state.dataset.initials || '?';
  }
}

function loadImage(file) {
  if (window.createImageBitmap) {
    return createImageBitmap(file).catch(() => loadImageElement(file));
  }
  return loadImageElement(file);
}

function loadImageElement(file) {
  return new Promise((resolve, reject) => {
    const url = URL.createObjectURL(file);
    const img = new Image();
    img.onload = () => { URL.revokeObjectURL(url); resolve(img); };
    img.onerror = () => { URL.revokeObjectURL(url); reject(new Error('Foto tidak dapat dibuka. Coba pilih file JPG atau PNG.')); };
    img.src = url;
  });
}

// Potong tengah menjadi persegi lalu perkecil ke 512×512 JPEG. Menggambar
// ulang ke canvas juga membuang metadata EXIF (mis. lokasi GPS).
async function toSquareJpeg(file) {
  if (!file.type.startsWith('image/')) throw new Error('Pilih file foto JPG, PNG, atau WebP.');
  if (file.size > MAX_SOURCE_BYTES) throw new Error('Ukuran foto terlalu besar. Pilih foto yang lebih kecil.');
  const source = await loadImage(file);
  const width = source.width || source.naturalWidth;
  const height = source.height || source.naturalHeight;
  if (!width || !height) throw new Error('Foto tidak dapat dibuka. Coba pilih foto lain.');
  const side = Math.min(width, height);
  const size = Math.max(64, Math.min(OUTPUT_SIZE, side));
  const canvas = document.createElement('canvas');
  canvas.width = size;
  canvas.height = size;
  const context = canvas.getContext('2d');
  context.fillStyle = '#ffffff'; // latar putih untuk PNG transparan
  context.fillRect(0, 0, size, size);
  context.drawImage(source, (width - side) / 2, (height - side) / 2, side, side, 0, 0, size, size);
  if (source.close) source.close();
  const blob = await new Promise((resolve) => canvas.toBlob(resolve, 'image/jpeg', 0.88));
  if (!blob) throw new Error('Foto tidak dapat diproses. Coba pilih foto lain.');
  return blob;
}

async function uploadPhoto(input) {
  const file = input.files?.[0];
  input.value = '';
  if (!file) return;
  const region = document.querySelector('#profileRegion');
  const button = document.querySelector('[data-profile-photo-pick]');
  const label = button?.querySelector('span');
  const previousLabel = label?.textContent;
  if (button) button.disabled = true;
  if (label) label.textContent = 'Mengunggah…';
  try {
    const blob = await toSquareJpeg(file);
    const form = new FormData();
    form.append('photo', blob, 'profil.jpg');
    const response = await fetch(input.dataset.uploadUrl, {
      method: 'POST',
      body: form,
      credentials: 'same-origin',
      headers: { 'X-CSRF-Token': csrfToken(), 'HX-Request': 'true' },
    });
    const html = await response.text();
    if (!response.ok) {
      if (response.status === 401) throw new Error('Sesi berakhir. Silakan login kembali.');
      if (response.status === 403) throw new Error('Halaman sudah terlalu lama terbuka. Muat ulang halaman lalu coba lagi.');
      throw new Error(html.trim().slice(0, 200) || 'Foto gagal diunggah.');
    }
    if (region) {
      region.innerHTML = html;
      if (window.htmx) window.htmx.process(region);
      refreshIcons();
      syncSidebar();
    }
  } catch (error) {
    toast(error.message || 'Foto gagal diunggah.', true);
    if (button) button.disabled = false;
    if (label && previousLabel) label.textContent = previousLabel;
  }
}

document.addEventListener('click', (event) => {
  if (!event.target.closest('[data-profile-photo-pick]')) return;
  document.querySelector('#profilePhotoInput')?.click();
});

document.addEventListener('change', (event) => {
  if (event.target instanceof HTMLInputElement && event.target.id === 'profilePhotoInput') {
    uploadPhoto(event.target);
  }
});

document.body.addEventListener('htmx:afterSwap', (event) => {
  if (event.detail?.target?.id === 'profileRegion') syncSidebar();
});
