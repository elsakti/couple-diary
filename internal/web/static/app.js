// Progressive enhancement: semua form tetap jalan tanpa file ini. Yang ditambahkan:
// simpan tanpa muat ulang, draft jurnal lokal, dan notifikasi saat gagal.
document.documentElement.classList.add('js');

const DRAFT_PREFIX = 'draft:';
const draftKey = (field) => `${DRAFT_PREFIX}${document.body.dataset.user}:${field.dataset.draft}`;

// Storage bisa ditolak browser (mode privat, kuota); draft hanya kenyamanan, bukan syarat.
const storage = {
  get(key) { try { return localStorage.getItem(key); } catch { return null; } },
  set(key, value) { try { localStorage.setItem(key, value); } catch { /* abaikan */ } },
  remove(key) { try { localStorage.removeItem(key); } catch { /* abaikan */ } },
  clearDrafts() {
    try {
      Object.keys(localStorage).filter((k) => k.startsWith(DRAFT_PREFIX)).forEach((k) => localStorage.removeItem(k));
    } catch { /* abaikan */ }
  },
};

let toastTimer;
function toast(text) {
  const el = document.getElementById('toast');
  el.textContent = text;
  el.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { el.hidden = true; }, 5000);
}

// Satu antrean membuat respons selalu diterapkan sesuai urutan aksi pengguna.
let queue = Promise.resolve();
function send(form) {
  const body = new URLSearchParams(new FormData(form));
  const job = queue.then(async () => {
    let res;
    try {
      res = await fetch(form.action, { method: 'POST', body, headers: { 'X-Requested-With': 'fetch' } });
    } catch {
      throw new Error('Tidak ada koneksi. Belum tersimpan, coba lagi.');
    }
    if (new URL(res.url).pathname === '/login') {
      location.assign('/login');
      throw new Error('Sesi habis. Masuk lagi untuk melanjutkan.');
    }
    const text = await res.text();
    if (!res.ok) throw new Error(text.trim());
    return new DOMParser().parseFromString(text, 'text/html');
  });
  queue = job.catch(() => {});
  return job;
}

function swap(doc, id) {
  const next = doc.getElementById(id);
  const current = document.getElementById(id);
  if (next && current) current.replaceWith(next);
}

function restoreDraft() {
  const field = document.querySelector('[data-draft]');
  const saved = field && !field.value ? storage.get(draftKey(field)) : null;
  if (!saved) return;
  field.value = saved;
  field.closest('details').open = true;
}

async function saveRegion(form) {
  const button = form.querySelector('button');
  const { region } = form.dataset;
  const draft = form.querySelector('[data-draft]');
  const refocus = 'refocus' in form.dataset;
  button.disabled = true;
  try {
    const doc = await send(form);
    if (draft) storage.remove(draftKey(draft));
    swap(doc, region);
    swap(doc, 'week');
    restoreDraft();
    if (refocus) {
      const next = document.querySelector(`#${region} [data-first]`);
      const panel = next?.closest('details');
      if (panel) panel.open = true;
      next?.focus();
    }
  } catch (err) {
    button.disabled = false;
    toast(err.message);
  }
}

function updateProgress() {
  const label = document.querySelector('#tasks [data-progress]');
  const boxes = [...document.querySelectorAll('#tasks [data-quiet] input[type=checkbox]')];
  const done = boxes.filter((b) => b.checked).length;
  if (!label) return;
  label.textContent = `${done} dari ${boxes.length} selesai`;
  document.querySelector('#tasks progress').value = done;
}

document.addEventListener('submit', (event) => {
  const form = event.target;
  if (form.dataset.confirm && !confirm(form.dataset.confirm)) {
    event.preventDefault();
    return;
  }
  if ('logout' in form.dataset) storage.clearDrafts();
  if (form.dataset.region) {
    event.preventDefault();
    saveRegion(form);
  }
});

document.addEventListener('change', async (event) => {
  const field = event.target;
  const form = field.form;
  if (form && 'autosubmit' in form.dataset && field.value) form.requestSubmit();
  if (field.name === 'tab') {
    try { sessionStorage.setItem('tab', field.id); } catch { /* abaikan */ }
  }
  if (form && 'quiet' in form.dataset) {
    const wanted = field.checked;
    updateProgress();
    try {
      await send(form);
    } catch (err) {
      field.checked = !wanted;
      updateProgress();
      toast(err.message);
    }
  }
});

document.addEventListener('input', (event) => {
  const field = event.target;
  if (!('draft' in field.dataset)) return;
  if (field.value) storage.set(draftKey(field), field.value);
  else storage.remove(draftKey(field));
});

// Panel yang baru dibuka langsung siap diketik; menu "+" menutup saat menyentuh area lain.
document.addEventListener('click', (event) => {
  const summary = event.target.closest('.add > summary');
  if (summary && !summary.parentElement.open) {
    setTimeout(() => summary.parentElement.querySelector('[data-first]')?.focus());
  }
  const menu = document.querySelector('.create[open]');
  if (menu && !menu.contains(event.target)) menu.open = false;
});
document.addEventListener('keydown', (event) => {
  const menu = event.key === 'Escape' && document.querySelector('.create[open]');
  if (menu) { menu.open = false; menu.querySelector('summary').focus(); }
});

// Android/desktop punya prompt instalasi; Safari iOS tidak, jadi hanya bisa diberi petunjuk.
let installPrompt;
const installCard = document.querySelector('[data-install]');
const isIOS = /iPhone|iPad/.test(navigator.userAgent) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1);
if (installCard) {
  const button = installCard.querySelector('[data-install-button]');
  if (isIOS && !navigator.standalone) {
    installCard.querySelector('[data-install-hint]').textContent = 'Di Safari, ketuk Bagikan, lalu Tambah ke Layar Utama.';
    button.hidden = true;
    // Tidak ada event "sudah terpasang" di iOS, jadi cukup tampil di halaman Akun.
    installCard.hidden = location.pathname !== '/settings';
  }
  button.addEventListener('click', async () => {
    installPrompt.prompt();
    await installPrompt.userChoice;
    installCard.hidden = true;
  });
}
window.addEventListener('beforeinstallprompt', (event) => {
  event.preventDefault();
  installPrompt = event;
  if (installCard) installCard.hidden = false;
});

restoreDraft();

// Menu "+" selalu menulis ke halaman sendiri, walau tab terakhir adalah halaman pasangan.
const adding = new URLSearchParams(location.search).get('add');
let tabId = adding ? 'tab-mine' : null;
try { tabId ??= sessionStorage.getItem('tab'); } catch { /* abaikan */ }
const tab = tabId && document.getElementById(tabId);
if (tab) tab.checked = true;
if (adding) {
  const field = document.getElementById(adding)?.querySelector('[data-first]');
  field?.scrollIntoView({ block: 'center' });
  field?.focus({ preventScroll: true });
}

if ('serviceWorker' in navigator) navigator.serviceWorker.register('/sw.js').catch(() => {});
