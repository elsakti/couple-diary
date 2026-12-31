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
    // Pengeluaran yang tanggalnya diganti tidak ada lagi di halaman ini, jadi ikut pindah ke sana.
    const { d, date } = form.elements;
    if (d && date && d.value !== date.value) {
      location.assign(`/?d=${date.value}`);
      return;
    }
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

// PDF tidak pernah dibuka sebagai halaman: di aplikasi terpasang pratinjaunya tidak punya tombol
// kembali. iOS terpasang tidak bisa mengunduh langsung, jadi berkasnya lewat lembar Bagikan.
let unsaved; // { url, file } yang sudah dibuat tetapi belum sempat dibagikan
async function download(form) {
  const button = form.querySelector('button');
  const url = `${form.action}?${new URLSearchParams(new FormData(form))}`;
  button.disabled = true;
  try {
    const file = unsaved?.url === url ? unsaved.file : await fetchFile(url);
    unsaved = null;
    if (isIOS && navigator.standalone) {
      if (!navigator.canShare?.({ files: [file] })) throw new Error('iPhone ini belum bisa menyimpan dari aplikasi. Unduh lewat Safari.');
      try {
        await navigator.share({ files: [file] });
      } catch (err) {
        if (err.name === 'AbortError') return; // lembar Bagikan ditutup
        // iOS hanya mengizinkan tepat setelah ketukan; laporan yang lama dibuat perlu ketukan kedua.
        unsaved = { url, file };
        throw new Error('Laporan sudah siap. Ketuk Unduh PDF sekali lagi untuk menyimpan.');
      }
      return;
    }
    const link = document.createElement('a');
    link.href = URL.createObjectURL(file);
    link.download = file.name;
    link.click();
    setTimeout(() => URL.revokeObjectURL(link.href), 60000);
    toast('Laporan diunduh. Cek folder unduhan.');
  } catch (err) {
    toast(err.message);
  } finally {
    button.disabled = false;
  }
}

async function fetchFile(url) {
  let res;
  let data;
  try {
    res = await fetch(url, { headers: { 'X-Requested-With': 'fetch' } });
    data = await res.blob();
  } catch {
    throw new Error('Tidak ada koneksi. Coba lagi.');
  }
  if (res.redirected) {
    location.assign('/login');
    throw new Error('Sesi habis. Masuk lagi untuk melanjutkan.');
  }
  if (!res.ok) throw new Error((await data.text()).trim());
  const name = res.headers.get('Content-Disposition')?.match(/filename="(.+)"/)?.[1] ?? 'laporan.pdf';
  return new File([data], name, { type: 'application/pdf' });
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
  if ('download' in form.dataset) {
    event.preventDefault();
    download(form);
  }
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

// Tooltip grafik. Semua angkanya juga ada di tabel "Lihat angkanya".
const tipBox = document.getElementById('tip');
function showTip(event) {
  const hit = event.target.closest?.('.hit');
  if (!hit) { tipBox.hidden = true; return; }
  const [title, ...rows] = hit.dataset.tip.split('\n');
  tipBox.replaceChildren(title, ...rows.map((row) => {
    const [kind, amount, name] = row.split('\t');
    const line = document.createElement('p');
    const value = document.createElement('strong');
    value.textContent = amount;
    if (kind) {
      const key = document.createElement('i');
      key.className = kind;
      line.append(key);
    }
    line.append(value, name);
    return line;
  }));
  tipBox.hidden = false;
  const area = hit.getBoundingClientRect();
  const left = area.left + area.width / 2 - tipBox.offsetWidth / 2;
  tipBox.style.left = `${Math.max(8, Math.min(left, document.documentElement.clientWidth - tipBox.offsetWidth - 8))}px`;
  tipBox.style.top = `${Math.max(8, area.top - tipBox.offsetHeight - 6) + scrollY}px`;
}
if (tipBox) {
  document.addEventListener('pointermove', showTip);
  document.addEventListener('pointerdown', showTip);
}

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

// Pengingat harian lewat Web Push. Izin diminta hanya saat tombol ditekan; iOS mewajibkannya.
const pushCard = document.querySelector('[data-push]');
if (pushCard) setupPush(pushCard);

async function setupPush(card) {
  const text = card.querySelector('[data-push-text]');
  const [on, off, test] = ['on', 'off', 'test'].map((k) => card.querySelector(`[data-push-${k}]`));
  card.hidden = false;
  if (!('serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window)) {
    text.textContent = isIOS && !navigator.standalone
      ? 'Di iPhone, pasang dulu aplikasi ini: di Safari ketuk Bagikan, lalu Tambah ke Layar Utama. Setelah itu buka dari ikonnya dan aktifkan pengingat di sini.'
      : 'Browser ini belum mendukung notifikasi.';
    return;
  }

  const post = async (path, endpoint) => {
    let res;
    try {
      res = await fetch(path, { method: 'POST', body: new URLSearchParams({ endpoint }), headers: { 'X-Requested-With': 'fetch' } });
    } catch {
      throw new Error('Tidak ada koneksi. Coba lagi.');
    }
    if (res.redirected) location.assign('/login');
    if (!res.ok) throw new Error((await res.text()).trim());
  };
  const show = (active) => {
    const blocked = Notification.permission === 'denied';
    text.textContent = blocked
      ? 'Notifikasi diblokir. Izinkan dulu untuk situs ini di pengaturan browser atau ponsel, lalu buka lagi halaman ini.'
      : active ? 'Aktif di perangkat ini, setiap hari pukul 20.00.' : 'Notifikasi setiap hari pukul 20.00 untuk mencatat pengeluaran.';
    on.hidden = active || blocked;
    off.hidden = !active;
    test.hidden = !active || blocked;
  };
  const action = (button, run) => button.addEventListener('click', async () => {
    button.disabled = true;
    try { await run(); } catch (err) { toast(err.message); }
    button.disabled = false;
  });

  action(on, async () => {
    if (await Notification.requestPermission() !== 'granted') { show(false); return; }
    const registration = await navigator.serviceWorker.ready;
    let sub;
    try {
      // Browser bisa menunggu layanan push tanpa batas, jadi tombolnya diberi batas sendiri.
      sub = await Promise.race([
        registration.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: card.dataset.push }),
        new Promise((_, reject) => { setTimeout(reject, 30000); }),
      ]);
    } catch {
      throw new Error('Browser gagal mendaftarkan notifikasi. Cek koneksi, lalu coba lagi.');
    }
    try {
      await post('/push/subscribe', sub.endpoint);
    } catch (err) {
      await sub.unsubscribe();
      throw err;
    }
    show(true);
  });
  action(off, async () => {
    const sub = await (await navigator.serviceWorker.ready).pushManager.getSubscription();
    if (sub) {
      await post('/push/unsubscribe', sub.endpoint);
      await sub.unsubscribe();
    }
    show(false);
  });
  action(test, async () => {
    await post('/push/test', '');
    toast('Contoh dikirim. Tunggu beberapa detik.');
  });

  show(false);
  try {
    const sub = await (await navigator.serviceWorker.ready).pushManager.getSubscription();
    // Daftarkan ulang: server bisa saja sudah membuang langganan ini, atau akunnya berganti.
    if (sub) await post('/push/subscribe', sub.endpoint);
    show(Boolean(sub));
  } catch { /* tetap tampil sebagai belum aktif */ }
}
