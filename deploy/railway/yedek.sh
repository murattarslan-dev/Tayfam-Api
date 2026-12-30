#!/bin/bash
# Gece yedeği (ADR-0052), Railway zamanlanmış servisi. Üç döküm alınır, core
# bunları age ile şifreleyip R2'ye yükler. Biri düşerse yükleme başlamaz.
set -euo pipefail
umask 077
BACKUP_DIR=$(mktemp -d); export BACKUP_DIR
trap 'rm -rf "$BACKUP_DIR"' EXIT
export TAYFAM_ENV=prod
# prod'un age açık anahtarı (gizli değil); özel anahtar platform sahibindedir.
export BACKUP_AGE_RECIPIENT=age1exdxmtqa7tqg3zckqywllzfnx3apqgntgqtvzxxv3ee0lplursws4pnwtz
export PGHOST="$DB_HOST" PGSSLMODE=require PGCONNECT_TIMEOUT=10
for db in identity core chat; do
  o="${db^^}_DB_OWNER_PASSWORD"
  PGUSER="$db" PGPASSWORD="${!o:?}" PGDATABASE="$db" \
    pg_dump --format=custom --no-password --file="$BACKUP_DIR/$db.dump"
  pg_restore --list "$BACKUP_DIR/$db.dump" > /dev/null
done
/app/core backup
