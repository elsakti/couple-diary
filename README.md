# Diary Berdua

Jurnal, task harian, dan pengeluaran untuk pasangan. Dua akun, catatan terpisah, saling bisa membaca.
Go + SQLite + vanilla JS, satu binary, satu dependensi (`mattn/go-sqlite3`).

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

Build di laptop atau CI, bukan di VPS 1 GB: kompilasi SQLite memakan banyak RAM.

```sh
docker build -t couple-diary:latest .
docker save couple-diary:latest | gzip | ssh vps 'gunzip | docker load'
```

Di VPS, buat satu folder (misalnya `/srv/couple-diary`), salin `compose.yml`, `scripts/`, dan `.env.example` ke sana, lalu:

```sh
cp .env.example .env      # isi SIGNUP_CODE
docker compose up -d --no-build
curl http://127.0.0.1:7090/healthz      # harus menjawab: ok
```

### Sambungkan ke reverse proxy

Alurnya di VPS NAT:

```
browser -> IP publik:port publik -> (NAT provider) -> reverse proxy, HTTPS -> 127.0.0.1:7090
```

Port 7090 hanya terbuka di dalam VPS. Jangan di-forward di panel provider; yang di-forward adalah port HTTPS
milik reverse proxy. Kalau 7090 bentrok, ganti `HOST_PORT` di `.env` dan sesuaikan alamat di proxy.

Pilih sesuai proxy yang dipakai, ganti `dua.domain.com`, lalu reload.

**nginx**, di dalam blok `server` yang sudah punya sertifikat untuk `dua.domain.com`:

```nginx
location / {
    proxy_pass http://127.0.0.1:7090;
    proxy_set_header Host $http_host;   # wajib untuk proteksi CSRF; $host membuang nomor port
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
}
```

**Caddy**, header `Host` dan `X-Forwarded-For` sudah diurus otomatis:

```caddy
dua.domain.com {
    reverse_proxy 127.0.0.1:7090
}
```

Kalau Caddy mendengarkan di port HTTPS selain 443, tulis juga port-nya: `dua.domain.com:PORT`.

Contoh di atas untuk proxy yang terpasang langsung di VPS. Kalau proxy-nya berjalan di container, `127.0.0.1`
menunjuk ke container itu sendiri: hubungkan keduanya ke satu network Docker dan arahkan ke `http://couple-diary:7090`.

### Buka dari luar

- Port publik 443 tersedia: `https://dua.domain.com`
- Port publik lain: `https://dua.domain.com:PORT_PUBLIK`

HTTPS wajib: cookie sesi memakai `Secure`, jadi login lewat `http://` tidak akan berhasil.

### Setelah kedua akun dibuat

Kosongkan `SIGNUP_CODE` di `.env`, lalu `docker compose up -d --no-build` lagi. Pendaftaran tertutup.

### Kalau bermasalah

| Gejala | Periksa |
| --- | --- |
| 502 dari proxy | `docker compose ps` dan `curl http://127.0.0.1:7090/healthz` di VPS |
| 403 saat login atau menyimpan | Header `Host` tidak diteruskan utuh; di nginx pakai `$http_host` |
| Login berhasil tapi kembali ke halaman login | Situs dibuka lewat `http://`, bukan `https://` |
| Tidak bisa dibuka dari luar sama sekali | Port forwarding di panel provider, DNS domain, dan firewall VPS |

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
internal/web/           handler, keamanan, template, aset statis
```

Aturan yang harus dijaga saat menambah fitur:

- Membaca catatan selalu lewat `store.Mine` atau `store.Partner`. Jangan menerima id pasangan dari request.
- `UPDATE` dan `DELETE` selalu menyertakan `user_id`.
- Perubahan skema ditambahkan ke `migrations`, bukan mengedit `schema.sql`.

## PWA

Android dan desktop menampilkan tombol "Pasang" otomatis; di iPhone lewat Safari, Bagikan, Tambah ke Layar Utama.
Instalasi butuh HTTPS (localhost dikecualikan). Isi diary sengaja tidak disimpan offline, supaya tidak tertinggal di
perangkat setelah logout. Yang di-cache hanya aset dan halaman "Tidak ada koneksi".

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
