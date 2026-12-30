#!/usr/bin/env bash
# scripts/oracle.sh'in cluster gerektirmeyen parçalarını dener (CI: Betik testleri).
set -euo pipefail
cd "$(dirname "$0")/.."
# shellcheck source=scripts/oracle.sh
source scripts/oracle.sh
fail() { echo "BAŞARISIZ: $*" >&2; exit 1; }
if ! command -v kubectl > /dev/null; then kubectl() { [ "$1" = kustomize ] && shift; kustomize build "$@"; }; fi

# 1) iptables: yalnızca FORWARD reddi kalkar, iSCSI ve INPUT reddi kalır.
in='*filter
:INPUT ACCEPT [0:0]
:FORWARD ACCEPT [0:0]
:OUTPUT ACCEPT [463:49013]
:InstanceServices - [0:0]
-A INPUT -m state --state RELATED,ESTABLISHED -j ACCEPT
-A INPUT -p tcp -m state --state NEW -m tcp --dport 22 -j ACCEPT
-A INPUT -j REJECT --reject-with icmp-host-prohibited
-A FORWARD -j REJECT --reject-with icmp-host-prohibited
-A OUTPUT -d 169.254.0.0/16 -j InstanceServices
-A InstanceServices -d 169.254.0.2/32 -p tcp -m owner --uid-owner 0 -m tcp --dport 3260 -j ACCEPT
COMMIT'
out=$(patch_rules <<< "$in")
[[ $out != *"-A FORWARD -j REJECT"* ]] || fail "FORWARD reddi duruyor"
[[ $out == *"--uid-owner 0"* ]] || fail "iSCSI kuralı silindi"
[[ $out == *"tayfam-pod -j ACCEPT"$'\n'"-A INPUT -j REJECT"* ]] || fail "pod izni INPUT reddinden önce değil"
[ "$(patch_rules <<< "$out")" = "$out" ] || fail "ikinci çalıştırma farklı sonuç verdi"

# 2) Prova tanımı prod overlay'ine uygulanınca tünel ve yedek kapalı,
#    vds-cluster yok; geri kalan her şey aynı.
d=$(mktemp -d -p deploy/apps); trap 'rm -rf "$d"' EXIT
staging_manifests_checked > "$d/all.txt"
python3 - "$d" <<'P'
import sys, yaml
d = sys.argv[1]
ks = [x for x in yaml.safe_load_all(open(d + "/all.txt")) if x["metadata"]["name"] == "tayfam-prod"]
assert len(ks) == 1, ks
s = ks[0]["spec"]
assert s["path"] == "./apps/prod" and s["decryption"]["secretRef"]["name"] == "sops-age", s
yaml.safe_dump({"resources": ["../prod"], "patches": s["patches"]}, open(d + "/kustomization.yaml", "w"))
P
kubectl kustomize "$d" > "$d/prova.txt"
kubectl kustomize deploy/apps/prod > "$d/prod.txt"
python3 - "$d" <<'P'
import sys, yaml
def load(f): return {(x["kind"], x["metadata"]["name"]): x for x in yaml.safe_load_all(open(f)) if x}
a, b = load(sys.argv[1] + "/prod.txt"), load(sys.argv[1] + "/prova.txt")
assert a[("Deployment", "cloudflared")]["spec"]["replicas"] == 1
assert b[("Deployment", "cloudflared")]["spec"]["replicas"] == 0
assert b[("CronJob", "yedek")]["spec"]["suspend"] is True
assert set(a) - set(b) == {("Kustomization", "vds-cluster")}, set(a) - set(b)
assert {k for k in b if a[k] != b[k]} == {("Deployment", "cloudflared"), ("CronJob", "yedek")}
P
echo "oracle.sh: tamam"
