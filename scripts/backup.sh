#!/bin/sh
# Backup harian: salinan konsisten, keluar dari container, lalu ke storage di luar VPS.
# Cron: 15 2 * * * RCLONE_REMOTE=r2:diary-backup /srv/couple-diary/scripts/backup.sh
set -eu
umask 077
cd "$(dirname "$0")/.."

name="diary-$(date +%Y%m%d-%H%M%S).db"
mkdir -p backups
docker exec couple-diary /couple-diary backup "/data/$name"
docker cp "couple-diary:/data/$name" "backups/$name"
docker run --rm -v "$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/data"}}{{.Name}}{{end}}{{end}}' couple-diary):/data" alpine rm "/data/$name"
gzip "backups/$name"

if [ -n "${RCLONE_REMOTE:-}" ]; then
  rclone copy "backups/$name.gz" "$RCLONE_REMOTE"
else
  echo "PERINGATAN: RCLONE_REMOTE kosong, backup hanya ada di server ini" >&2
fi
find backups -name 'diary-*.db.gz' -mtime +14 -delete
