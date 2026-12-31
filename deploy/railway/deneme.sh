#!/usr/bin/env bash
# Railway image'larını Docker'da birlikte çalıştırır (CI): boş birim, gerçek
# Postgres 18, prod ayarları, atılabilir anahtarlar. Tünel açılmaz.
set -euo pipefail
cd "$(dirname "$0")/../.."
n=tayfam-deneme d=$(mktemp -d)
clean() { docker rm -f $n-pg $n-tek > /dev/null 2>&1 || true; docker network rm $n > /dev/null 2>&1 || true; rm -rf "$d"; }
trap clean EXIT
clean; mkdir -p "$d"
docker build -q -f deploy/railway/postgres/Dockerfile -t $n-pg .
docker build -q -f deploy/railway/Dockerfile -t $n-tek .
docker build -q -f deploy/railway/Dockerfile.yedek -t $n-yedek .

key() { head -c 32 /dev/urandom | base64 -w0; }
sa=$(openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 2> /dev/null | jq -Rsc '{type:"service_account",project_id:"deneme",private_key_id:"a1",private_key:.,client_email:"x@deneme.iam.gserviceaccount.com",client_id:"1",token_uri:"https://oauth2.googleapis.com/token"}')
{
  echo "DB_HOST=$n-pg"
  for db in IDENTITY CORE CHAT; do echo "${db}_DB_OWNER_PASSWORD=$(openssl rand -hex 16)"; echo "${db}_DB_APP_PASSWORD=$(openssl rand -hex 16)"; done
} > "$d/db.env"
{
  cat "$d/db.env"
  echo "AUTH_SIGNING_KEY=ci:$(key)"; echo "IDENTITY_BIRTHDATE_KEYS=1:$(key)"; echo "CHAT_MESSAGE_KEYS=1:$(key)"
  echo "IDENTITY_DATA_EXPORT_KEYS=1:$(key)"
  echo "MEDIA_R2_ACCOUNT_ID=$(openssl rand -hex 16)"; echo "MEDIA_R2_BUCKET=deneme-kova"
  echo "MEDIA_R2_ACCESS_KEY_ID=$(openssl rand -hex 16)"; echo "MEDIA_R2_SECRET_ACCESS_KEY=$(openssl rand -hex 32)"
  echo "INTEGRITY_SERVICE_ACCOUNT=$sa"; echo "CHAT_FCM_SERVICE_ACCOUNT=$sa"
} > "$d/tek.env"

docker network create $n > /dev/null
docker run -d --name $n-pg --network $n --env-file "$d/db.env" -e POSTGRES_PASSWORD="$(openssl rand -hex 16)" $n-pg > /dev/null
docker run -d --name $n-tek --network $n --env-file "$d/tek.env" -p 127.0.0.1:18000:8000 $n-tek > /dev/null
for _ in $(seq 1 60); do curl -sf -m 3 http://127.0.0.1:18000/ && ok=1 && break; sleep 2; done
[ "${ok:-}" = 1 ] || { docker logs --tail 40 $n-pg; docker logs --tail 60 $n-tek; echo "hazır olmadı" >&2; exit 1; }

# Taşıma yolu: owner, TLS ve kanal bağlamayla; ağdan superuser giremez.
q() { docker run --rm --network $n --env-file "$d/db.env" -e PGSSLMODE=require -e PGCHANNELBINDING=require --entrypoint bash $n-yedek -c "PGPASSWORD=\$CORE_DB_OWNER_PASSWORD psql -qAt -h $n-pg -U $1 -d core -c 'SELECT 1'"; }
[ "$(q core)" = 1 ]
if q postgres > /dev/null 2>&1; then echo "superuser ağdan girebiliyor" >&2; exit 1; fi

# Dökümler alınabiliyor mu (yükleme R2 bilgisi olmadan bilerek düşer).
out=$(docker run --rm --network $n --env-file "$d/db.env" $n-yedek 2>&1) && { echo "yedek R2'siz başarılı görünüyor" >&2; exit 1; }
grep -q 'R2 erişim bilgisi yok' <<< "$out" || { echo "$out" >&2; exit 1; }
# R2'ye TLS ile bağlanmak için kök sertifikalar gerekir.
docker run --rm --entrypoint grep $n-yedek -q 'BEGIN CERTIFICATE' /etc/ssl/certs/ca-certificates.crt
docker stats --no-stream --format '{{.Name}} {{.MemUsage}}' $n-pg $n-tek
echo "railway: tamam"
