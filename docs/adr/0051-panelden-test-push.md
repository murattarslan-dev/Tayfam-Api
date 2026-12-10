# ADR-0051: Panelden test push'u (chat AdminService)

- **Durum:** Kabul edildi (platform sahibi, 2026-12-10, sohbette; T-75)
- **Tarih:** 2026-12-10
- **Karar veren:** Murat Arslan (2026-12-10 sohbeti: "Ops'a test push'u
  gönder"; Ops mimariye uymazsa panelde yönetim ucu).
- **İlgili:** [ADR-0008](0008-kvkk-ve-platform-yonetimi.md),
  [ADR-0011](0011-guvenlik-ilkesi-ihlal-varsayimi.md),
  [ADR-0019](0019-push-bildirimleri.md),
  [ADR-0036](0036-push-firebase-installation-id.md)

## Bağlam

Prod'da push'lar telefonlara düşmüyordu ve nedeni (FCM'in FID hedefini
reddetmesi mi, kullanıcının bağlı sayılması mı) görülemiyordu. Platform
sahibi, bir kullanıcının cihazlarına test push'u gönderip FCM'in token
başına ham cevabını görmek istedi; ilk öneri Tayfam Ops'tu.

Tayfam Ops (`internal/ops`, `cmd/tayfam-ops`) platform sahibinin
bilgisayarında, yalnızca 127.0.0.1'de çalışan bir secret üretme aracıdır:
betikleri çalıştırıp değerleri doğrudan sops'a verir. Hiçbir ortamın
veritabanına ya da FCM anahtarının açık haline erişmez; erişmesi için
chat'in veritabanı parolası ve FCM servis hesabı platform sahibinin
bilgisayarına açık halde gelmek zorunda kalırdı (CLAUDE.md kural 2 ve 6).

## Karar

1. Test push'u **chat'in yeni `AdminService.SendTestPush`** metodudur
   (`proto/tayfam/chat/v1/admin.proto`). Yalnızca admin token'ı kabul eder
   (`auth.Guard` admin yolu); her çağrıda identity'ye aynı token'la
   `AdminAuthService.GetAdmin` sorulur (core'daki gibi). Uygulama ve servis
   token'ları reddedilir.
2. Panelde kullanıcı ayrıntısında "Test push'u gönder" düğmesi
   (`POST /kullanicilar/{id}/test-push`, admin.yaml). CSRF denetimlidir;
   veri değiştirmediği için gerekçe ve son 5 dakikada giriş istemez ve
   platform denetim kaydına yazılmaz.
3. Gönderim kullanıcının her `push_tokens` satırına ayrı ayrı yapılır;
   bağlılık (`online`) ve sessize alma atlanmaz. Mesaj içeriksizdir: tür
   `test`, çeviri anahtarları `push_test_title` / `push_test_body`, TTL 10
   dakika, kuyruk ve bildirim kaydı yok.
4. Panel token başına platform, tür, token'ın **ilk 6 karakteri**, sonuç,
   FCM'in HTTP durumu, hata kodu ve reddedilen alanı görür. Token'ın tamamı
   dönmez. **Token silinmez:** geçersiz token'ı olağan işçi bir sonraki
   gönderimde siler (ADR-0019 madde 5).
5. chat'in log satırı (`test push`) yalnızca sayıları, platform/tür
   dağılımını ve hata özetini taşır; kullanıcı kimliği ve token yazılmaz.

## Gerekçe

- FCM anahtarı ve token'lar zaten yalnızca chat'tedir; ucu oraya koymak
  yeni bir sır taşımaz. Ops'a erişim vermek hasarı büyütürdü (ADR-0011).
- Panelin yedi koruma katmanı (Cloudflare Access, Google girişi, ayrı admin
  token'ı, identity'nin `platform_admins` denetimi) aynen geçerlidir.

## Ele geçirilirse

Panel oturumunu ele geçiren biri, bir kullanıcının cihazlarına içeriksiz
test bildirimleri gönderebilir ve cihaz sayısını, platformunu ve token'ların
ilk 6 karakterini görebilir. Mesaj metni, kişi ya da konum taşımaz; token'ın
tamamı hiçbir yere dönmez. Bu kişi zaten panelde oturum kapatma ve yaptırım
yetkisine sahiptir.

## Sonuçlar

- İstemcide `push_test_title` / `push_test_body` henüz yoktur: Android'de
  bildirim başlıksız (uygulama adıyla), iOS'ta anahtar metniyle görünebilir;
  dokunulunca tür tanınmadığı için Bildirimler sekmesi açılır. Tayfam-App'te
  iki dilde metin için issue açılır.
- Test push'u denetim kaydına girmez; gerekirse ayrı bir iş olarak chat'ten
  identity'ye denetim olayı eklenebilir.
