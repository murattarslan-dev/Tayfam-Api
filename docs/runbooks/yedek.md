# Veritabanı yedeği (ADR-0052)

Her gece 02.00'de (İstanbul) R2'deki `tayfam-prod-private` bucket'ına
`yedek/tayfam-<tarih>.tar.age` yazılır; 30 gün saklanır. Dosya prod'un age
anahtarıyla şifrelidir.

## Hemen yedek al ve kontrol et (VDS'te)

```sh
IS=yedek-elle-$(date +%s)
kubectl -n tayfam-prod create job --from=cronjob/yedek "$IS"
sleep 60; kubectl -n tayfam-prod get "job/$IS"
kubectl -n tayfam-prod logs "job/$IS" -c yukle   # "yedek yüklendi" ve boyutu
```

Yüklenmediyse hangi dökümde düştüğü: `kubectl -n tayfam-prod get pods -l
app.kubernetes.io/name=yedek`, sonra o pod için `logs <pod> -c dump-identity`
(ya da `dump-core`, `dump-chat`).

Gece çalışmalarının durumu: `kubectl -n tayfam-prod get cronjob,jobs`.
Aynı gün ikinci çalışma o günün dosyasını yeniler.

## Geri yükleme

Dosya kişisel veri içerir; açık halini iş bitince sil. Gerekenler: `age`,
prod'un age özel anahtarı (parola yöneticisinde) ve R2 panelinden indirilen
yedek. Hedefte servisler durdurulmuş, veritabanları ve roller Flux ile
oluşmuş olmalıdır (`docs/runbooks/vds-kurulumu.md`).

```sh
umask 077; mkdir geri
age -d -i prod-age.key tayfam-TARIH.tar.age | tar -xf - -C geri
for db in identity core chat; do
  kubectl -n tayfam-prod exec -i tayfam-pg-1 -c postgres -- \
    pg_restore --clean --if-exists --single-transaction --exit-on-error -d "$db" < "geri/$db.dump"
done
rm -rf geri
```

Deneme (2026-12-29, yerel, boş şemalı veritabanları, PostgreSQL 16): döküm →
şifreleme → açma → boş veritabanına geri yükleme; tablo sayıları aynı
(19 / 107 / 24). Prod yedeğiyle deneme henüz yapılmadı.
