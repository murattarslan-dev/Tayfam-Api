#!/bin/bash
# Boş birimde bir kez çalışır: servis başına veritabanı, sahip ve çalışma
# zamanı kullanıcısı (ADR-0015). Parolalar Railway değişkenlerinden gelir.
set -euo pipefail
for db in identity core chat; do
  o="${db^^}_DB_OWNER_PASSWORD" a="${db^^}_DB_APP_PASSWORD"
  psql -v ON_ERROR_STOP=1 -q -U postgres -d postgres \
    -v db="$db" -v app="${db}_app" -v op="${!o:?}" -v ap="${!a:?}" <<'S'
CREATE ROLE :"db" LOGIN CONNECTION LIMIT 20 PASSWORD :'op';
CREATE ROLE :"app" LOGIN NOINHERIT CONNECTION LIMIT 20 PASSWORD :'ap';
CREATE DATABASE :"db" OWNER :"db" TEMPLATE template0 ENCODING 'UTF8'
  LOCALE_PROVIDER icu ICU_LOCALE 'tr-TR' LOCALE 'C';
S
done
# Yalnızca TLS ve SCRAM; herkes yalnızca kendi veritabanına. Süper kullanıcı
# ağdan bağlanamaz.
cat > "$PGDATA/pg_hba.conf" <<'H'
local     all      postgres                   trust
hostnossl all      all               all      reject
hostssl   identity identity          all      scram-sha-256
hostssl   identity identity_app      all      scram-sha-256
hostssl   core     core              all      scram-sha-256
hostssl   core     core_app          all      scram-sha-256
hostssl   chat     chat              all      scram-sha-256
hostssl   chat     chat_app          all      scram-sha-256
host      all      all               all      reject
H
