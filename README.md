# Diary Berdua

Jurnal, task harian, dan pengeluaran untuk pasangan. Dua akun, catatan terpisah, saling bisa membaca.
Pengeluaran bisa diambil dari dompet (saldonya hanya terlihat oleh pemiliknya) dan diunduh sebagai laporan PDF.
Ada juga anggaran per kategori, pengeluaran rutin, target tabungan bersama, dan patungan (siapa nalangin siapa).
Dasbor merangkum satu bulan dalam grafik, sendiri atau berdua.
Go + SQLite + vanilla JS, satu binary, dua dependensi (`mattn/go-sqlite3` dan `go-pdf/fpdf`).

## Jalankan lokal

Butuh Go 1.25+ dan gcc.

```sh
SIGNUP_CODE=coba COOKIE_SECURE=false go run .
```

Buka http://localhost:7090, buat dua akun (pakai jendela incognito untuk yang kedua), lalu hubungkan di Pengaturan.

```sh
go test -race ./...
```

## Deploy

Salin seluruh folder project ke VPS (misalnya ke `/srv/couple-diary`), lalu di folder itu:

```sh
cp .env.example .env      # sekali saja, isi SIGNUP_CODE dan BIND_IP
docker compose up -d --build
curl http://BIND_IP:7090/healthz      # ganti BIND_IP dengan nilainya; harus menjawab: ok
```

### Update

Push dulu dari laptop. Di VPS, backup selagi versi lama masih jalan, baru perbarui:

```sh
cd /srv/couple-diary
sh scripts/backup.sh
docker tag couple-diary:latest couple-diary:sebelumnya
git pull --ff-only
docker compose up -d --build
docker compose ps      # tunggu sampai healthy
```

`.env` tidak ikut git, jadi isinya di VPS tetap.

Database naik versi otomatis saat aplikasi pertama kali jalan. Versi lama menolak membuka database yang sudah naik,
jadi untuk kembali: restore backup tadi (lihat Operasional), `docker tag couple-diary:sebelumnya couple-diary:latest`,
lalu `docker compose up -d --no-build`.

### Kalau RAM tidak cukup

Kalau build di VPS gagal dengan `signal: killed`, RAM-nya kurang. Build di laptop lalu kirim image-nya:

```sh
docker build -t couple-diary:latest .
docker save couple-diary:latest | gzip | ssh vps 'gunzip | docker load'
```

Setelah itu di VPS pakai `docker compose up -d --no-build`.

### Sambungkan domain

Provider NAT menyediakan reverse proxy (Caddy) yang mengurus HTTPS:

```
browser -> https://dua.domain.com -> Caddy milik provider -> IP privat VPS:7090
```

1. `.env`: isi `BIND_IP` dengan IP privat VPS, yaitu angka pertama dari `hostname -I` (misalnya `10.x.x.x`).
   Jangan `0.0.0.0`, karena app ikut terbuka lewat IPv6 publik.
2. DNS: buat A record `dua.domain.com` ke IP publik VPS NAT.
3. Panel provider, menu domain: arahkan `dua.domain.com` ke port internal `7090`, protokol HTTP.
4. Buka `https://dua.domain.com`, tanpa port.

Tidak perlu port forwarding tambahan. HTTPS wajib: cookie sesi memakai `Secure`, jadi login lewat
`http://IP:PORT` tidak akan berhasil.

### Setelah kedua akun dibuat

Kosongkan `SIGNUP_CODE` di `.env`, lalu `docker compose up -d` lagi. Pendaftaran tertutup.

### Kalau bermasalah

| Gejala | Periksa |
| --- | --- |
| 502 dari Caddy | `BIND_IP` di `.env` harus IP privat VPS, port di panel harus 7090 (HTTP), dan `docker compose ps` harus sehat |
| 403 saat login atau menyimpan | Proxy tidak meneruskan header `Host` asli |
| Login berhasil tapi kembali ke halaman login | Situs dibuka lewat `http://`, bukan `https://` |
| Tidak bisa dibuka dari luar sama sekali | DNS domain dan pengaturan domain di panel provider |

## Operasional

| Kebutuhan | Perintah |
| --- | --- |
| Backup | `scripts/backup.sh`, jadwalkan lewat cron dengan `RCLONE_REMOTE` |
| Lupa password | `docker exec -i couple-diary /couple-diary reset-password <username>` |
| Log | `docker logs couple-diary` |

Jangan menyalin `diary.db` langsung saat aplikasi jalan: data terbaru bisa masih di file `-wal`.

Restore: hentikan app, ganti `diary.db` di volume dengan hasil backup yang sudah di-`gunzip`, hapus
`diary.db-wal` dan `diary.db-shm`, pastikan pemiliknya UID 65532, lalu jalankan lagi. Uji sekali sebelum benar-benar butuh.

## Struktur

```
main.go                 konfigurasi, server, subcommand
internal/store/         skema dan semua SQL; aturan akses ada di entries.go (Scope)
internal/web/           handler, keamanan, laporan PDF, template, aset statis
```

Aturan yang harus dijaga saat menambah fitur:

- Membaca catatan selalu lewat `store.Mine` atau `store.Partner`. Jangan menerima id pasangan dari request.
- `UPDATE` dan `DELETE` selalu menyertakan `user_id`.
- Dompet dan saldonya hanya untuk pemiliknya. Pengeluaran pasangan tidak boleh membawa nama dompet.
- Yang mengubah saldo dompet harus masuk ke view `wallet_moves`; saldo selalu dihitung dari sana, tidak disimpan.
- Anggaran dan jadwal rutin hanya untuk pemiliknya. Target dan patungan terlihat berdua, tanpa nama dompet pasangan.
- Hutang patungan menunjuk orangnya (`split_with`), jadi tidak terbawa ke pasangan lain. Catatan privat tidak bisa dibagi.
- Perubahan skema ditambahkan ke `migrations`, bukan mengedit `schema.sql`.

## PWA

Android dan desktop menampilkan tombol "Pasang" otomatis; di iPhone lewat Safari, Bagikan, Tambah ke Layar Utama.
Instalasi butuh HTTPS (localhost dikecualikan). Isi diary sengaja tidak disimpan offline, supaya tidak tertinggal di
perangkat setelah logout. Yang di-cache hanya aset dan halaman "Tidak ada koneksi".

### Pengingat harian

Aktifkan per perangkat di Akun, Pengingat. Notifikasi dikirim pukul 20.00 menurut `APP_TZ` lewat Web Push, dan isinya
teks tetap tanpa data diary. Di iPhone butuh iOS 16.4+ dan aplikasi harus sudah dipasang ke Layar Utama. Server perlu
akses HTTPS keluar. Kunci pengirimnya dibuat otomatis dan tersimpan di database, jadi ikut ter-backup.

### Pengeluaran rutin

Dicatat otomatis oleh server pada tanggalnya menurut `APP_TZ`. Kalau server mati saat jatuh tempo, semuanya dicatat
dengan tanggal aslinya begitu server hidup lagi, tanpa dobel.

## Lisensi aset

- Ilustrasi: Open Doodles oleh Pablo Stanley (CC0), diwarnai ulang
- Ikon: Lucide (ISC)
- Font: Gantari oleh Lafontype (SIL OFL 1.1)

Teks lisensi ada di `licenses/`.

## Batasan

- Server bisa membaca isi diary; tidak ada enkripsi end-to-end. Siapa pun yang punya akses root atau file backup bisa membacanya.
- Satu zona waktu untuk semua pengguna (`APP_TZ`).
- Rate limit disimpan di memori: hanya untuk satu instance dan ter-reset saat restart.
- Reset password hanya lewat server, belum ada email.
# couple-diary
