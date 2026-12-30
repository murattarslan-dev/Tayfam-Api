# prod'u Oracle'a taşıma (ADR-0053)

Komutlar sunucuların kendisinde çalışır; telefondan SSH yeterlidir.
`api.tayfam.app` geçiş anına kadar eski sunucuda kalır.

## 1. Oracle hesabı ve sunucu (panel)

- Home region **Germany Central (Frankfurt)**; sonradan değişmez.
- Hesapta 2FA açık. "Pay As You Go"ya geçilmez.
- Compute → Create instance: Ubuntu **24.04** (aarch64, "Minimal" değil),
  `VM.Standard.A1.Flex`, **2 OCPU, 4 GB**, public IPv4 açık, kendi SSH **açık**
  anahtarın.
- VCN güvenlik listesine dokunma: varsayılan yalnızca SSH'a izin verir.
- "Out of host capacity": başka availability domain dene ya da sonra tekrarla.

## 2. Prova kurulumu (yeni sunucu; kesinti yok)

Önkoşul: ARM image'larını içeren sürüm prod'da.

```sh
ssh ubuntu@ORACLE_IP
git clone --depth 1 -b main https://github.com/murattarslan-dev/Tayfam-Api tayfam && cd tayfam
tmux new -A -s tasima
./scripts/oracle.sh kur      # prod age özel anahtarını sorar (ekranda görünmez)
```

Sonunda dört servis "ok" olmalı. Tünel ve gece yedeği burada kapalıdır.

## 3. Geçiş (~10 dakika kesinti)

Önce: Aydınlatma Metni'nin yeni sürümü yayında; o günün yedeği R2'de.

```sh
# Eski sunucu
git clone --depth 1 -b main https://github.com/murattarslan-dev/Tayfam-Api tayfam && cd tayfam
./scripts/oracle.sh eski-durdur ~/son.tar      # tablo/satır sayılarını yazar

# Telefon ya da bilgisayar: dökümü bir sunucudan diğerine aktar
ssh ESKI 'cat son.tar' | ssh ubuntu@ORACLE_IP 'umask 077; cat > son.tar'

# Yeni sunucu
./scripts/oracle.sh geri-yukle ~/son.tar       # sayılar eskisiyle aynı olmalı
./scripts/oracle.sh ac
curl -s https://api.tayfam.app/v1/status
```

Kontrol: uygulamada giriş, tayfa ve mesajlar; `admin.tayfam.app`; elle bir
yedek ([yedek.md](yedek.md)). Sonra iki sunucuda da `rm ~/son.tar`.

## Geri dönüş

Önce yeni sunucuda tünel kapatılır, sonra eski sunucu açılır. İki tünel birden
açılırsa istekler iki farklı veritabanına bölünür. `ac`'tan sonra yeni
sunucuya yazılan veri geri dönüşte kaybolur.

```sh
# Yeni sunucu
kubectl -n flux-system patch kustomization tayfam-prod --type merge -p '{"spec":{"suspend":true}}'
kubectl -n tayfam-prod scale deploy/cloudflared --replicas=0
kubectl -n tayfam-prod patch cronjob yedek -p '{"spec":{"suspend":true}}'
# Eski sunucu
./scripts/oracle.sh eski-ac
```

Eski sunucu birkaç gün servisleri kapalı bekler, sonra iptal edilir.
