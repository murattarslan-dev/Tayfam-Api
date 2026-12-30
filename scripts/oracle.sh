#!/usr/bin/env bash
# prod'u Komuta VDS'inden Oracle Always Free (ARM) sunucusuna taşır
# (ADR-0053, docs/runbooks/oracle-tasima.md). Sunucuların kendisinde çalışır.
#
#   Yeni sunucu:  ./scripts/oracle.sh kur            sertleştirme, k3s, Flux, prova kurulumu
#                 ./scripts/oracle.sh durum          pod'lar ve /v1/status
#                 ./scripts/oracle.sh geri-yukle F   F (.tar ya da .tar.age) dökümünü yükler
#                 ./scripts/oracle.sh ac             tüneli ve gece yedeğini açar (geçiş anı)
#   Eski sunucu:  ./scripts/oracle.sh eski-durdur F  servisleri durdurur, son dökümü F'ye yazar
#                 ./scripts/oracle.sh eski-ac        geri dönüş: eski sunucuyu yeniden açar
#
# İki sunucu aynı tünel token'ını ve yedek adını kullanır. Prova kurulumunda
# tünel ve gece yedeği bu yüzden kapalıdır: açık olsalardı istekler boş
# veritabanına düşer, boş yedek gerçeğinin üzerine yazılırdı.
set -euo pipefail

NS=tayfam-prod
APPS=(gateway identity core chat)
DBS=(identity core chat)
K3S_VERSION="${K3S_VERSION:-v1.37.2+k3s1}"
FLUX_VERSION=2.10.0
FLUX_SHA256_ARM64=c3c435052e5e18156858bc73f26bcadb62821a6e30951b4b302beb4e65a532c2
PROD_AGE_PUB=age1exdxmtqa7tqg3zckqywllzfnx3apqgntgqtvzxxv3ee0lplursws4pnwtz
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

die() { echo "HATA: $*" >&2; exit 1; }
say() { echo; echo "== $*"; }
k() { kubectl -n "$NS" "$@"; }

# Oracle'ın Ubuntu imajı kendi iptables kurallarıyla gelir ve ufw ile
# değiştirilirse sunucu açılmayabilir. Yalnızca k3s'i engelleyen FORWARD
# reddi kaldırılır ve pod ağından node'a izin eklenir; iSCSI kuralları kalır.
# Dışarıdan gelen trafik hem buradaki INPUT reddiyle hem VCN güvenlik
# listesiyle kapalıdır (yalnızca SSH).
patch_rules() { # stdin: rules.v4, stdout: yeni hali; ikinci çalıştırma aynı sonucu verir
  awk '
    /^-A FORWARD -j REJECT/ { next }
    /tayfam-pod/ { next }
    /^-A INPUT -j REJECT/ { print "-A INPUT -i cni0 -s 10.42.0.0/16 -m comment --comment tayfam-pod -j ACCEPT" }
    /^# tayfam-raw/ { exit }
    { print }
  '
  # Pod'lar sunucunun metadata servisine (80) ve açılış diskine (iSCSI 3260)
  # ulaşamaz. DNS de 169.254.169.254 üzerindedir, o yüzden adres kapatılmaz.
  cat <<'R'
# tayfam-raw
*raw
:PREROUTING ACCEPT [0:0]
:OUTPUT ACCEPT [0:0]
-A PREROUTING -i cni0 -d 169.254.0.0/16 -p tcp -m multiport --dports 80,3260 -j DROP
COMMIT
R
}

harden() {
  say "Güncellemeler ve sertleştirme"
  export DEBIAN_FRONTEND=noninteractive
  sudo -E apt-get update -q
  sudo -E apt-get -yq full-upgrade
  sudo -E apt-get -yq install age jq unattended-upgrades
  sudo timedatectl set-timezone UTC
  if [[ "$(sudo ufw status 2>/dev/null || true)" == *"Status: active"* ]]; then
    die "ufw açık. Oracle imajında ufw kullanılmaz: 'sudo ufw disable' ile kapatıp yeniden çalıştır."
  fi

  sudo tee /etc/ssh/sshd_config.d/10-tayfam.conf > /dev/null <<'C'
PermitRootLogin no
PasswordAuthentication no
KbdInteractiveAuthentication no
MaxAuthTries 3
LoginGraceTime 20
X11Forwarding no
AllowAgentForwarding no
AllowTcpForwarding local
C
  sudo sshd -t
  sudo systemctl reload ssh

  sudo tee /etc/apt/apt.conf.d/52tayfam-unattended > /dev/null <<'C'
APT::Periodic::Update-Package-Lists "1";
APT::Periodic::Unattended-Upgrade "1";
Unattended-Upgrade::Automatic-Reboot "true";
Unattended-Upgrade::Automatic-Reboot-Time "01:30";
Unattended-Upgrade::Remove-Unused-Kernel-Packages "true";
C

  if [ "$(sysctl -n kernel.apparmor_restrict_unprivileged_unconfined 2>/dev/null || echo 0)" = 1 ]; then
    # Bkz. vds-kurulumu.md, "Ubuntu 26.04: AppArmor".
    echo 'kernel.apparmor_restrict_unprivileged_unconfined = 0' | sudo tee /etc/sysctl.d/60-tayfam-apparmor.conf > /dev/null
    sudo sysctl -q --system
  fi

  local rules=/etc/iptables/rules.v4 tmp
  [ -f "$rules" ] || die "$rules yok; bu Oracle'ın Ubuntu imajı değil gibi. Çıktıyı sohbete yapıştır."
  tmp=$(mktemp)
  sudo cat "$rules" | patch_rules > "$tmp"
  sudo iptables-restore --test "$tmp" || die "iptables kuralları geçersiz; hiçbir şey değiştirilmedi."
  [ -f "$rules.oracle" ] || sudo cp -p "$rules" "$rules.oracle"
  sudo install -m 640 -o root -g root "$tmp" "$rules"
  rm -f "$tmp"
}

install_k3s() {
  if command -v k3s > /dev/null; then
    say "k3s kurulu: $(k3s --version | head -1)"
  else
    say "k3s $K3S_VERSION"
    # Kurallar k3s'ten önce yüklenir; sonra yüklemek k3s zincirlerini silerdi.
    sudo iptables-restore /etc/iptables/rules.v4
    curl -sfL "https://raw.githubusercontent.com/k3s-io/k3s/${K3S_VERSION}/install.sh" -o /tmp/k3s-install.sh
    sudo INSTALL_K3S_VERSION="$K3S_VERSION" \
      INSTALL_K3S_EXEC="server --disable traefik --disable servicelb --write-kubeconfig-mode 600 --secrets-encryption --node-name tayfam-prod" \
      sh /tmp/k3s-install.sh
    rm -f /tmp/k3s-install.sh
  fi
  mkdir -p ~/.kube
  sudo install -m 600 -o "$(id -un)" -g "$(id -gn)" /etc/rancher/k3s/k3s.yaml ~/.kube/config
  export KUBECONFIG=$HOME/.kube/config
  # shellcheck disable=SC2016
  grep -q 'KUBECONFIG=' ~/.bashrc || echo 'export KUBECONFIG=$HOME/.kube/config' >> ~/.bashrc
  for _ in $(seq 1 60); do [[ "$(kubectl get nodes 2>/dev/null || true)" == *" Ready"* ]] && break; sleep 3; done
  kubectl get nodes
  sudo k3s secrets-encrypt status | head -1
}

install_flux() {
  if ! command -v flux > /dev/null; then
    say "Flux $FLUX_VERSION"
    local d; d=$(mktemp -d)
    curl -sfL "https://github.com/fluxcd/flux2/releases/download/v${FLUX_VERSION}/flux_${FLUX_VERSION}_linux_arm64.tar.gz" -o "$d/flux.tgz"
    echo "$FLUX_SHA256_ARM64  $d/flux.tgz" | sha256sum -c - > /dev/null || die "Flux indirmesi doğrulanamadı"
    tar -xzf "$d/flux.tgz" -C "$d" flux
    sudo install -m 755 "$d/flux" /usr/local/bin/flux
    rm -rf "$d"
  fi
  flux install --components=source-controller,kustomize-controller
}

# Anahtar ekrana, diske ve komut geçmişine yazılmaz. Yanlış (ör. dev) anahtar
# burada yakalanır.
read_age_key() {
  local pub
  read -rsp "Prod age özel anahtarı (AGE-SECRET-KEY-…, ekranda görünmez): " AGE_KEY < /dev/tty; echo
  pub=$(age-keygen -y <<< "$AGE_KEY" 2>/dev/null) || die "Bu bir age özel anahtarı değil."
  [ "$pub" = "$PROD_AGE_PUB" ] || die "Bu prod'un anahtarı değil (açık hali: $pub)."
  echo "Anahtar prod'a ait."
}

load_age_key() {
  if kubectl -n flux-system get secret sops-age > /dev/null 2>&1; then echo "sops-age zaten var"; return; fi
  read_age_key
  printf '%s\n' "$AGE_KEY" | kubectl -n flux-system create secret generic sops-age --from-file=age.agekey=/dev/stdin
  unset AGE_KEY
}

# deploy/clusters/vds'in prova hali: tünel 0 kopya, gece yedeği durdurulmuş,
# Flux'ın kendi tanımlarını geri yazan vds-cluster yok.
staging_docs() {
  local d; d=$(mktemp -d)
  cp "$ROOT"/deploy/clusters/vds/*.yaml "$d/"
  cat > "$d/prova.yaml" <<'Y'
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: tayfam-prod
  namespace: flux-system
spec:
  patches:
    - patch: |
        apiVersion: apps/v1
        kind: Deployment
        metadata:
          name: cloudflared
          namespace: tayfam-prod
        spec:
          replicas: 0
    - patch: |
        apiVersion: batch/v1
        kind: CronJob
        metadata:
          name: yedek
          namespace: tayfam-prod
        spec:
          suspend: true
    - patch: |
        apiVersion: kustomize.toolkit.fluxcd.io/v1
        kind: Kustomization
        metadata:
          name: vds-cluster
          namespace: tayfam-prod
        $patch: delete
Y
  printf 'patches:\n  - path: prova.yaml\n' >> "$d/kustomization.yaml"
  kubectl kustomize "$d"
  rm -rf "$d"
}

# Yeni cluster'da CNPG, core ve chat veritabanlarını template1'in yerel ayarı
# yüzünden açamayabilir (flux-kurulumu.md, "Veritabanı oluşmuyor").
wait_databases() {
  say "Postgres ve veritabanları (ilk kurulumda 5-10 dakika)"
  local i fixed=0 ok
  for i in $(seq 1 120); do
    ok=$(k get databases.postgresql.cnpg.io -o json 2>/dev/null | jq '[.items[] | select(.status.applied == true)] | length' 2>/dev/null || echo 0)
    [ "${ok:-0}" -ge 2 ] && { echo "veritabanları hazır"; return; }
    if [ $fixed = 0 ] && [[ "$(k get databases.postgresql.cnpg.io -o json 2>/dev/null || true)" == *"incompatible with the collation"* ]]; then
      echo "template1 yeniden oluşturuluyor"
      k exec -i tayfam-pg-1 -c postgres -- psql -q -v ON_ERROR_STOP=1 <<'S'
ALTER DATABASE template1 IS_TEMPLATE false;
DROP DATABASE template1;
CREATE DATABASE template1 WITH TEMPLATE template0 ENCODING 'UTF8'
  LOCALE_PROVIDER icu ICU_LOCALE 'tr-TR' LOCALE 'C.UTF-8' IS_TEMPLATE true;
S
      k delete databases.postgresql.cnpg.io --all
      flux reconcile kustomization tayfam-prod > /dev/null 2>&1 || true
      k rollout restart deploy/core deploy/chat || true
      fixed=1
    fi
    [ $((i % 6)) = 0 ] && k get pods --no-headers 2>/dev/null || true
    sleep 5
  done
  die "Veritabanları hazır olmadı. 'flux get all -A' ve 'kubectl -n $NS get pods' çıktısını sohbete yapıştır."
}

status() {
  k get pods -o wide
  local port=18080 pid out=""
  k port-forward svc/gateway "$port:8080" > /dev/null 2>&1 & pid=$!
  for _ in $(seq 1 10); do out=$(curl -sf -m 5 "http://127.0.0.1:$port/v1/status") && break; sleep 2; done
  kill "$pid" 2>/dev/null || true
  echo; echo "${out:-/v1/status cevap vermiyor}"
  [ -n "$out" ]
}

is_open() { [ "$(k get deploy cloudflared -o jsonpath='{.spec.replicas}' 2>/dev/null)" != 0 ]; }

cmd_kur() {
  [ "$(uname -m)" = aarch64 ] || die "Bu sunucu ARM değil ($(uname -m)); eski sunucuda mısın?"
  if command -v kubectl > /dev/null && k get deploy cloudflared > /dev/null 2>&1 && is_open; then
    die "Tünel burada açık: bu sunucu zaten prod. 'kur' çalıştırılmaz."
  fi
  harden
  install_k3s
  install_flux
  load_age_key
  say "Prova kurulumu (tünel ve gece yedeği kapalı)"
  local m; m=$(staging_manifests_checked)
  kubectl apply -f - <<< "$m"
  wait_databases
  for a in "${APPS[@]}"; do k rollout status "deploy/$a" --timeout=5m; done
  status
  say "Tamam. api.tayfam.app hâlâ eski sunucuda."
}

staging_manifests_checked() {
  local m
  m=$(staging_docs)
  [[ $m == *"replicas: 0"* && $m == *"suspend: true"* ]] || die "prova tanımı eksik"
  printf '%s\n' "$m"
}

cmd_geri_yukle() {
  local f="${1:-}" d db
  [ -s "$f" ] || die "Döküm dosyası yok ya da boş: $f"
  is_open && die "Tünel açık; canlı veritabanının üzerine yazılmaz."
  d=$(mktemp -d)
  # shellcheck disable=SC2064
  trap "rm -rf '$d'" EXIT
  if [[ $f == *.age ]]; then
    read_age_key
    age -d -i <(printf '%s\n' "$AGE_KEY") "$f" | tar -xf - -C "$d"
    unset AGE_KEY
  else
    tar -xf "$f" -C "$d"
  fi
  for db in "${DBS[@]}"; do [ -s "$d/$db.dump" ] || die "$db.dump eksik ya da boş"; done
  say "Servisler durduruluyor"
  kubectl -n flux-system patch kustomization tayfam-prod --type merge -p '{"spec":{"suspend":true}}'
  k scale "${APPS[@]/#/deploy/}" --replicas=0
  k wait --for=delete pod -l 'app.kubernetes.io/name in (gateway,identity,core,chat)' --timeout=2m
  for db in "${DBS[@]}"; do
    say "$db"
    k exec -i tayfam-pg-1 -c postgres -- \
      pg_restore --clean --if-exists --single-transaction --exit-on-error -d "$db" < "$d/$db.dump"
    counts "$db"
  done
  say "Yüklendi. Eski sunucunun sayılarıyla karşılaştır, sonra: ./scripts/oracle.sh ac"
}

# Her veritabanının toplam tablo ve satır sayısı; iki sunucuda karşılaştırılır.
counts() {
  k exec -i tayfam-pg-1 -c postgres -- psql -qAt -d "$1" <<'S'
SELECT current_database() || ': ' || count(*) || ' tablo, ' ||
  coalesce(sum((xpath('/row/n/text()', query_to_xml(format('SELECT count(*) AS n FROM %I.%I', table_schema, table_name), false, true, '')))[1]::text::bigint), 0) || ' satır'
FROM information_schema.tables
WHERE table_type = 'BASE TABLE' AND table_schema NOT IN ('pg_catalog', 'information_schema');
S
}

cmd_ac() {
  [ "$(uname -m)" = aarch64 ] || die "Bu eski sunucu; geri dönüş için 'eski-ac'."
  local a
  read -rp "Eski sunucuda 'eski-durdur' çalıştı ve son döküm buraya yüklendi mi? (evet) " a < /dev/tty
  [ "$a" = evet ] || die "vazgeçildi"
  kubectl apply -k "$ROOT/deploy/clusters/vds"
  kubectl -n flux-system patch kustomization tayfam-prod --type merge -p '{"spec":{"suspend":false}}'
  flux reconcile kustomization tayfam-prod --with-source --timeout=10m
  for a in "${APPS[@]}" cloudflared; do k rollout status "deploy/$a" --timeout=5m; done
  [ "$(k get cronjob yedek -o jsonpath='{.spec.suspend}')" = true ] && k patch cronjob yedek -p '{"spec":{"suspend":false}}'
  status
  say "Açıldı: curl -s https://api.tayfam.app/v1/status"
}

suspend_old() { # true | false
  kubectl -n flux-system patch kustomization tayfam-prod --type merge -p "{\"spec\":{\"suspend\":$1}}"
  k patch kustomization vds-cluster --type merge -p "{\"spec\":{\"suspend\":$1}}"
  k patch cronjob yedek -p "{\"spec\":{\"suspend\":$1}}"
}

cmd_eski_durdur() {
  local f="${1:-}" d db
  [ "$(uname -m)" = x86_64 ] || die "Bu yeni sunucu; 'eski-durdur' eskisinde çalışır."
  [ -n "$f" ] || die "Döküm dosyasının adını ver: eski-durdur ~/son.tar"
  [ ! -e "$f" ] || die "$f zaten var"
  suspend_old true
  k scale "${APPS[@]/#/deploy/}" deploy/cloudflared --replicas=0
  k wait --for=delete pod -l 'app.kubernetes.io/name in (gateway,identity,core,chat,cloudflared)' --timeout=2m
  umask 077
  d=$(mktemp -d)
  # shellcheck disable=SC2064
  trap "rm -rf '$d'" EXIT
  for db in "${DBS[@]}"; do
    k exec tayfam-pg-1 -c postgres -- pg_dump -Fc -d "$db" > "$d/$db.dump"
    [ -s "$d/$db.dump" ] || die "$db dökümü boş"
    counts "$db"
  done
  tar -cf "$f" -C "$d" "${DBS[@]/%/.dump}"
  say "Durdu, döküm: $f (kişisel veri; taşıma bitince sil). Geri dönüş: eski-ac"
}

cmd_eski_ac() {
  [ "$(uname -m)" = x86_64 ] || die "Bu yeni sunucu."
  local a
  read -rp "Yeni sunucuda tünel KAPALI mı? İkisi birden açık olamaz. (evet) " a < /dev/tty
  [ "$a" = evet ] || die "vazgeçildi"
  suspend_old false
  k scale "${APPS[@]/#/deploy/}" deploy/cloudflared --replicas=1
  for a in "${APPS[@]}" cloudflared; do k rollout status "deploy/$a" --timeout=5m; done
}

main() {
  case "${1:-}" in
    kur) cmd_kur ;;
    durum) status ;;
    geri-yukle) cmd_geri_yukle "${2:-}" ;;
    ac) cmd_ac ;;
    eski-durdur) cmd_eski_durdur "${2:-}" ;;
    eski-ac) cmd_eski_ac ;;
    *) sed -n '2,12p' "$0"; exit 2 ;;
  esac
}

if [ "${BASH_SOURCE[0]}" = "$0" ]; then main "$@"; fi
