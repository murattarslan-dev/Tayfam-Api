# ADR-0052: Günlük şifreli veritabanı yedeği (pg_dump → R2)

- **Durum:** Önerildi (PR'ı platform sahibi birleştirince "Kabul edildi")
- **Tarih:** 2026-12-29
- **Karar veren:** Murat Arslan (2026-12-29 sohbeti: yedek repodan kurulsun,
  R2'ye "tayfam" adıyla, her gece 02.00'de)
- **Değiştirdiği:** [ADR-0006](0006-dagitim-ve-ortamlar.md) (Barman Cloud ve
  sürekli WAL arşivi), [ADR-0011](0011-guvenlik-ilkesi-ihlal-varsayimi.md)
  madde 11 (ayrı bucket ve yedek anahtarı)

## Bağlam

Prod yayında ama yedeksizdi: VDS ya da disk kaybında bütün veri giderdi.
Barman yolu ayrı bucket, yeni R2 token'ı ve secret ister; yapılmadığı için
yedek hiç başlamadı. Veri küçük ve kullanıcı sayısı azdır.

## Karar

1. `yedek` CronJob'u (`deploy/apps/prod/yedek.yaml`) her gün 02.00'de
   (Europe/Istanbul) `identity`, `core` ve `chat` için `pg_dump` alır.
2. `core backup` dökümleri tek tar'da toplar, prod'un **age açık anahtarıyla**
   (`.sops.yaml`'daki alıcı) şifreler ve `yedek/tayfam-<tarih>.tar.age` adıyla
   yükler, boyutu doğrular. Eksik ya da boş dökümde yükleme yapılmaz.
3. 30 günden eski yedekler silinir; anahtar tarihten türetilir, bucket
   listelenmez. Yükleme başarısızsa hiçbir şey silinmez.
4. Hedef, core'un mevcut **private** bucket'ıdır (`core-r2`). `tayfam` adlı
   bucket kullanılmaz: özel alan adıyla herkese açık sunum için açılmıştır.
5. Yeni bağımlılık: `filippo.io/age`. Standart kütüphanede açık anahtarla
   dosya şifreleme biçimi yoktur; kendi biçimimizi yazmak kural 4'e aykırıdır.

## Kabul edilen sapmalar

- **Ayrı bucket ve anahtar yok.** core'un R2 token'ını ele geçiren biri
  yedekleri okuyamaz (şifreli) ama silebilir veya üzerine yazabilir.
- **WAL arşivi yok.** En kötü durumda son yedekten sonraki 24 saat kaybolur.
- **Bir iş üç veritabanına bağlanır** (kural 2). Her döküm ayrı container'da,
  yalnızca kendi parolasıyla çalışır; internete yükleyen container'da
  veritabanı parolası yoktur. Ağ izni pod düzeyindedir.

## Ele geçirilirse

`yedek` pod'unu çalışırken ele geçiren biri üç veritabanının tamamını okur;
bu, Postgres pod'unu ele geçirmekle eşdeğerdir. Bucket'ı ele geçiren biri
yalnızca şifreli dosya görür. age özel anahtarı `sops-age` secret'ında ve
platform sahibinin parola yöneticisindedir; sızarsa yedekler de okunur.

## Sonuçlar

- age özel anahtarı kaybolursa yedekler açılamaz.
- Silinen hesapların verisi yedeklerde en çok 30 gün daha kalır.
- R2'deki fotoğraflar bu yedeğe girmez.
- Başarısız iş için bildirim yoktur; `docs/runbooks/yedek.md` ile bakılır.
