#!/usr/bin/env bash
# prod'u VDS'teki k3s'ten Railway'e taşır (ADR-0054,
# docs/runbooks/railway-tasima.md). VDS'te çalışır.
#
#   gizliler           anahtarları cluster'dan Railway'e aktarır (ekrana yazmaz)
#   eski-durdur        VDS'teki servisleri, tüneli ve gece yedeğini durdurur
#   veri HOST PORT     üç veritabanını Railway'e yükler ve sayıları karşılaştırır
#   eski-ac            geri dönüş: VDS'i yeniden açar
#   temizle            bu betiğin bıraktığı geçici dosyaları siler
set -euo pipefail

NS=tayfam-prod
APPS=(gateway identity core chat cloudflared)
STATE=$HOME/.tayfam-railway
API=https://backboard.railway.com/graphql/v2
umask 077

die() { echo "HATA: $*" >&2; exit 1; }
k() { kubectl -n "$NS" "$@"; }

secret() { # secret anahtar
  local v; v=$(k get secret "$1" -o json | jq -er --arg k "$2" '.data[$k] | @base64d') || die "$1/$2 okunamadı"
  printf '%s' "$v"
}

# Token ve değerler komut satırında görünmesin diye curl'e dosyadan verilir.
gql() { # stdin: istek gövdesi
  curl -sS --fail-with-body -H @<(printf 'Project-Access-Token: %s' "$TOKEN") \
    -H 'Content-Type: application/json' --data-binary @- "$API"
}

db_passwords() {
  mkdir -p "$STATE"
  [ -s "$STATE/db" ] && return
  local d
  for d in IDENTITY CORE CHAT; do
    echo "${d}_DB_OWNER_PASSWORD=$(openssl rand -hex 24)"
    echo "${d}_DB_APP_PASSWORD=$(openssl rand -hex 24)"
  done > "$STATE/db"
}

cmd_gizliler() {
  command -v jq > /dev/null || die "jq yok: sudo apt install -y jq"
  local ids vars out
  read -rsp "Railway proje token'ı (ekranda görünmez): " TOKEN < /dev/tty; echo
  ids=$(gql <<< '{"query":"query { projectToken { projectId environmentId } }"}') || die "Railway token'ı kabul etmedi"
  jq -e .data.projectToken.projectId <<< "$ids" > /dev/null || die "Railway token'ı kabul etmedi"
  db_passwords
  vars=$(
    {
      jq -Rn '[inputs | split("=") | {(.[0]): .[1]}] | add' "$STATE/db"
      while read -r name s key; do
        secret "$s" "$key" | jq -Rs --arg n "$name" '{($n): .}'
      done <<'L'
AUTH_SIGNING_KEY identity-signing-key AUTH_SIGNING_KEY
IDENTITY_BIRTHDATE_KEYS identity-birthdate-key IDENTITY_BIRTHDATE_KEYS
IDENTITY_DATA_EXPORT_KEYS identity-export-key IDENTITY_DATA_EXPORT_KEYS
INTEGRITY_SERVICE_ACCOUNT identity-integrity service-account.json
APPLE_CLIENT_IDS identity-apple APPLE_CLIENT_IDS
APPLE_TEAM_ID identity-apple APPLE_TEAM_ID
APPLE_KEY_ID identity-apple APPLE_KEY_ID
APPLE_PRIVATE_KEY identity-apple APPLE_PRIVATE_KEY
CHAT_MESSAGE_KEYS chat-message-key CHAT_MESSAGE_KEYS
CHAT_FCM_SERVICE_ACCOUNT chat-fcm service-account.json
MEDIA_R2_ACCOUNT_ID core-r2 account-id
MEDIA_R2_BUCKET core-r2 bucket
MEDIA_R2_ACCESS_KEY_ID core-r2 access-key-id
MEDIA_R2_SECRET_ACCESS_KEY core-r2 secret-access-key
TUNNEL_TOKEN_BEKLEYEN cloudflared-token token
L
    } | jq -s add
  )
  [ "$(jq length <<< "$vars")" = 21 ] || die "beklenen 21 değer toplanamadı"
  # Ortak değişken olarak yazılır; hangi servisin hangisini göreceği ayrıca
  # seçilir. Tünel token'ı geçişe kadar başka adla durur.
  out=$(jq -n --argjson ids "$ids" --slurpfile v <(printf '%s' "$vars") '{
      query: "mutation($input: VariableCollectionUpsertInput!) { variableCollectionUpsert(input: $input) }",
      variables: {input: ($ids.data.projectToken + {variables: $v[0], skipDeploys: true})}
    }' | gql) || die "Railway değişkenleri yazılamadı"
  jq -e '.data.variableCollectionUpsert == true' <<< "$out" > /dev/null || die "Railway: $(jq -c '[.errors[]?.message]' <<< "$out")"
  echo "21 değer Railway'e yazıldı. Bu token'ı artık Railway panelinden silebilirsin."
}

suspend() { # true | false
  kubectl -n flux-system patch kustomization tayfam-prod --type merge -p "{\"spec\":{\"suspend\":$1}}"
  k patch kustomization vds-cluster --type merge -p "{\"spec\":{\"suspend\":$1}}"
  k patch cronjob yedek -p "{\"spec\":{\"suspend\":$1}}"
}

cmd_eski_durdur() {
  suspend true
  k scale "${APPS[@]/#/deploy/}" --replicas=0
  k wait --for=delete pod -l 'app.kubernetes.io/name in (gateway,identity,core,chat,cloudflared)' --timeout=2m
  echo "VDS durdu. Sıradaki: veri HOST PORT. Vazgeçersen: eski-ac"
}

cmd_eski_ac() {
  local a
  read -rp "Railway'de tünel KAPALI mı? İkisi birden açık olamaz. (evet) " a < /dev/tty
  [ "$a" = evet ] || die "vazgeçildi"
  suspend false
  k scale "${APPS[@]/#/deploy/}" --replicas=1
  local d; for d in "${APPS[@]}"; do k rollout status "deploy/$d" --timeout=5m; done
}

# Eklentilere (PostGIS) ait olmayan tabloların ve satırların sayısı.
COUNTS="SELECT count(*) || ' tablo, ' || coalesce(sum((xpath('/row/n/text()',
  query_to_xml(format('SELECT count(*) AS n FROM %s', c.oid::regclass), false, true, '')))[1]::text::bigint), 0) || ' satır'
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind = 'r' AND n.nspname NOT IN ('pg_catalog', 'information_schema') AND n.nspname NOT LIKE 'pg_toast%'
  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'e')"

cmd_veri() {
  local host="${1:-}" port="${2:-}" db pass key old new image
  [[ $host =~ ^[a-z0-9.-]+$ && $port =~ ^[0-9]+$ ]] || die "Kullanım: veri HOST PORT"
  [ -s "$STATE/db" ] || die "Önce 'gizliler'"
  [ "$(k get deploy cloudflared -o jsonpath='{.spec.replicas}')" = 0 ] || die "Önce 'eski-durdur': servisler yazarken alınan döküm eksik kalır"
  # Yükleyen pod default namespace'te: tayfam-prod'dan internete çıkış kapalı.
  image=$(k get cluster.postgresql.cnpg.io tayfam-pg -o jsonpath='{.spec.imageName}')
  kubectl -n default delete pod tasima --ignore-not-found --wait > /dev/null
  kubectl -n default run tasima --image="$image" --restart=Never --command -- sleep 3600 > /dev/null
  trap 'kubectl -n default delete pod tasima --wait=false > /dev/null' EXIT
  kubectl -n default wait --for=condition=Ready pod/tasima --timeout=2m > /dev/null
  for db in identity core chat; do
    key="${db^^}_DB_OWNER_PASSWORD"
    pass=$(sed -n "s/^$key=//p" "$STATE/db")
    echo "== $db"
    # Kanal bağlama, araya girip sahte sunucu olmayı engeller.
    # İlk satır parola, gerisi döküm. PostGIS şemada kullanılmıyor; Railway'de yok.
    { printf '%s\n' "$pass"; k exec tayfam-pg-1 -c postgres -- pg_dump -Fc --exclude-extension=postgis -d "$db"; } |
      kubectl -n default exec -i tasima -- bash -c \
        'IFS= read -r PGPASSWORD; export PGPASSWORD PGSSLMODE=require PGCHANNELBINDING=require
         pg_restore --clean --if-exists --no-owner --single-transaction --exit-on-error -h "$1" -p "$2" -U "$3" -d "$3"' \
        _ "$host" "$port" "$db"
    old=$(k exec tayfam-pg-1 -c postgres -- psql -qAt -d "$db" -c "$COUNTS")
    new=$(printf '%s\n' "$pass" | kubectl -n default exec -i tasima -- bash -c \
      'IFS= read -r PGPASSWORD; export PGPASSWORD PGSSLMODE=require PGCHANNELBINDING=require; psql -qAt -h "$1" -p "$2" -U "$3" -d "$3" -c "$4"' \
      _ "$host" "$port" "$db" "$COUNTS")
    echo "VDS: $old"; echo "Railway: $new"
    [ "$old" = "$new" ] || die "$db sayıları farklı; geçme, çıktıyı sohbete yapıştır (geri dönüş: eski-ac)"
  done
  echo "Üç veritabanı da aynı."
}

cmd_temizle() { rm -rf "$STATE"; kubectl -n default delete pod tasima --ignore-not-found; echo "temizlendi"; }

case "${1:-}" in
  gizliler) cmd_gizliler ;;
  eski-durdur) cmd_eski_durdur ;;
  veri) cmd_veri "${2:-}" "${3:-}" ;;
  eski-ac) cmd_eski_ac ;;
  temizle) cmd_temizle ;;
  *) sed -n '2,11p' "$0"; exit 2 ;;
esac
