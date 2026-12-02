# ADR-0048: Davranış sinyalleri günlük işi (behavior_flags)

- **Durum:** Önerildi (T-15). Büyüme sinyalinin asgari katılımı ve Keşfet
  etkisi ve mesaj isteği sinyalinde 5 isteğin "sınıra ulaştı" sayılması
  platform sahibinin 2026-12-01 kararlarıdır (sohbet).
- **Tarih:** 2026-12-01
- **İlgili:** [ADR-0012](0012-dogum-tarihi-ve-kotuye-kullanim.md) ("Kötüye
  kullanım tespiti"), [ADR-0047](0047-kelime-filtresi.md),
  [ADR-0002](0002-servis-sinirlari-ve-veri-sahipligi.md),
  [ADR-0015](0015-veritabani-rolleri.md),
  [ADR-0031](0031-sohbet-ekleri-fotograf-ve-yer.md) (chat → core olayları);
  proje dokümanı `tayfam/06-moderasyon-ve-topluluk.md` §3 "Davranış
  sinyalleri".

## Bağlam

ADR-0012 kötüye kullanımın içerik okunmadan, davranış sinyalleriyle de
izlenmesini kararlaştırdı: sinyaller sayılar üzerinden hesaplanır, chat
kendi sayımlarını olayla core'a iletir, eşik aşılınca hedef panelde
işaretlenir. Proje dokümanı (06-moderasyon §3) dört sinyali ve başlangıç
eşiklerini verir; eşikler yapılandırmadadır ve pilotta yanlış pozitif
oranına göre ayarlanır.

| Sinyal | Hedef | Başlangıç eşiği |
|---|---|---|
| Çoklu şikâyet | Tayfa / kullanıcı | 24 saatte 3 farklı kullanıcıdan |
| Yeni hesaplarla hızlı büyüme | Tayfa | ≥ 10 üye ve 7 günde katılanların %60'ından fazlası 7 günden yeni hesap |
| Toplu çıkış / yönetici engeli | Tayfa | ≥ 10 üye ve 7 günde üyelerin %30'undan fazlası ayrılır ya da 3+ üye bir yöneticiyi engeller |
| Yabancılara toplu mesaj isteği | Kullanıcı | Günlük istek sınırına 7 günde 3 kez ulaşmak |

## Karar

### 1. Ayrı tablo: `behavior_flags` (core, migration 00073)

Kelime filtresinin `moderation_flags` tablosu yeniden kullanılmaz; yapısı
(hedef başına bir açık işaret, `open` | `cleared` | `actioned`, panelde
gerekçeli karar, denetim kaydı) aynen kopyalanır. Gerekçe: o tablonun
hedefi metindir, kategorisi terim kategorisidir, açık işaret Keşfet'i
etkiler ve tayfası zorunludur; davranış işaretinin hedefi kişi de olabilir
ve Keşfet'i yalnızca tayfa hedefliyken, tayfa düzeyinde etkiler. Ayrıca `moderation_flags` aynı anda başka hedef
türlerine genişletiliyor (T-53); iki işi aynı şemaya bağlamamak çakışmayı
önler.

- Kolonlar: `target_type` (`tayfa` | `user`), `target_id`, tayfa
  işaretinde `tayfa_id` (cascade), `signals`, sayılar (`reporters`,
  `joins`, `new_account_joins`, `departures`, `admin_blockers`,
  `dm_limit_days`; açık işaret süresince görülen en yüksek değer), durum ve
  zamanlar. Metin, kişi listesi ya da sayının kaynağı tutulmaz.
- Hedef başına bir açık işaret; yeni sinyal açık işarete eklenir.
- **Karardan önce olan sayılmaz:** her sinyal sorgusu, olay zamanından sonra
  verilmiş bir karar varsa o olayı saymaz. Panel "sorun yok" dediğinde aynı
  şikâyetler/ayrılmalar işareti ertesi gün yeniden açmaz; sayım sıfırdan
  başlar.
- Kapanmış işaret kararından bir yıl sonra silinir; kişi hedefli işaret
  hesap silinince silinir (user.deleted); pilot öncesi sıfırlama tabloyu
  siler.
- core_app: `INSERT`, `SELECT`, `DELETE`; `UPDATE` yalnızca sinyaller,
  sayılar, durum ve zamanlar.

### 2. Hesaplama

- **core `behavior-signals` işi** (günlük, başlangıçta bir kez): tek
  transaction'da, işin advisory kilidiyle:
  - Çoklu şikâyet: tayfaya (tayfa ya da içeriği) ve kişiye
    (`subject_user_id`) pencerede şikâyette bulunan farklı kişi sayısı.
  - Hızlı büyüme: en az `MIN_MEMBERS` aktif üyesi olan ve pencerede en az
    `GROWTH_MIN_JOINS` katılım (kurucu hariç) alan tayfada katılanların
    yüzde `NEW_ACCOUNT_PERCENT`'inden fazlası yeni hesap. Asgari katılım
    platform sahibinin kararıdır (2026-12-01): 7 günde 5'ten az katılım
    varsa sinyal hesaplanmaz. **Hesap yaşı kullanıcı kimliğinden okunur:** kimlikler
    identity'de kayıtta üretilen UUIDv7'dir; ilk 48 bit oluşturma zamanıdır.
    core'a hesap açılış tarihi kopyalanmaz.
  - Toplu çıkış / yönetici engeli: pencerenin başındaki üye sayısı (bugünkü
    aktif üyeler + pencerede ayrılanlar) en az `MIN_MEMBERS` iken
    ayrılanlar (`member.left` denetim kaydı) yüzde `DEPARTURE_PERCENT`'ten
    fazla, ya da **aynı** aktif yöneticiyi engelleyen üye (ya da pencerede
    ayrılmış eski üye) sayısı en az `ADMIN_BLOCKERS`.
- **chat `dm-request-signal` işi** (günlük): pencerede, istek olarak açtığı
  konuşma sayısı bir günde (Europe/Istanbul) `DM_DAILY_REQUESTS`'e ulaşan
  günlerin sayısı `DM_LIMIT_DAYS`'e ulaşan kişiler için
  `chat.requests_counted` olayı (kişi, gün sayısı, pencere başı) yazar;
  outbox relay'i core'un `ChatEventService`'ine iletir. core olayı
  idempotent uygular; pencere başından sonra karar verilmişse ya da hesap
  silinmişse işaret açmaz.

### 3. Eşikler (ortam değişkeni, `internal/platform/config`)

| Değişken | Servis | Varsayılan |
|---|---|---|
| `BEHAVIOR_SIGNAL_REPORTS_WINDOW` | core | 24h |
| `BEHAVIOR_SIGNAL_REPORTERS` | core | 3 |
| `BEHAVIOR_SIGNAL_MIN_MEMBERS` | core | 10 |
| `BEHAVIOR_SIGNAL_GROWTH_WINDOW` | core | 168h |
| `BEHAVIOR_SIGNAL_GROWTH_MIN_JOINS` | core | 5 |
| `BEHAVIOR_SIGNAL_NEW_ACCOUNT_PERCENT` | core | 60 (fazlası) |
| `BEHAVIOR_SIGNAL_NEW_ACCOUNT_AGE` | core | 168h |
| `BEHAVIOR_SIGNAL_DEPARTURES_WINDOW` | core | 168h |
| `BEHAVIOR_SIGNAL_DEPARTURE_PERCENT` | core | 30 (fazlası) |
| `BEHAVIOR_SIGNAL_ADMIN_BLOCKERS` | core | 3 |
| `BEHAVIOR_SIGNAL_DM_WINDOW` | chat | 168h |
| `BEHAVIOR_SIGNAL_DM_DAILY_REQUESTS` | chat | 5 |
| `BEHAVIOR_SIGNAL_DM_LIMIT_DAYS` | chat | 3 |

Sınır dışı değer (ör. eşik 1, pencere 1 saatten kısa) servisin başlamasını
engeller. Deploy manifestlerine değer eklenmez; varsayılanlar koddadır.

### 4. Panel

- `AdminService.ListBehaviorFlags`, `DecideBehaviorFlag` (karar türü
  `ModerationDecision`). Karar gerekçe ve son 5 dakikada giriş ister.
- Gateway sayfası `/davranis` ("Davranış sinyalleri"): hedef (tayfa adı,
  aktif üye sayısı, durumu ya da kişinin görünen adı), sinyaller, sayılar.
- Denetim kaydı: `moderation.signal_cleared` / `moderation.signal_actioned`;
  hedef tayfa ya da kullanıcı.
- **Keşfet (platform sahibinin 2026-12-01 kararı):** tayfa hedefli açık
  davranış işareti, kelime filtresiyle aynı biçimde, panel işareti
  kapatana ("Sorun yok" / "İşlem yapıldı") kadar tayfanın etkinliklerini
  Keşfet'ten gizler: `discover_event_visible` (migration 00073) bir koşul
  daha alır; akış ve Keşfet'ten katılım aynı fonksiyonu kullanır. Tayfa
  içi etkilenmez. Kişi hedefli işaretler (kişi şikâyeti, mesaj isteği)
  Keşfet'i etkilemez.
- Bunun dışında işaret hiçbir şeyi gizlemez ya da engellemez. İşlem
  panelin mevcut araçlarıyla yapılır (askı, yaptırım).

## Gerekçe

- Sayılar zaten core'da (şikâyet, üyelik, denetim kaydı, engel) ve chat'te
  (istek konuşmaları) var; yeni kişisel veri toplanmaz.
- Hesap yaşını UUIDv7'den okumak, identity'den core'a yeni bir alan
  kopyalamadan çalışır ("tutmadığın veri çalınamaz").
- chat yalnızca kimlik ve gün sayısı gönderir; mesaj, alıcı ve konuşma chat'te
  kalır.
- "Karardan önce olan sayılmaz" kuralı, 7 günlük pencereli bir günlük işin
  aynı olayları her gün yeniden işaretlemesini önler.

## Sonuçlar ve bilinen sınırlar

- chat, core'un o istekte verdiği günlük sınırı (5 ya da 20) tutmaz; bir gün
  `DM_DAILY_REQUESTS` (varsayılan 5, alt sınır) istekle "sınıra ulaşıldı"
  sayılır. Sınırı 20 olan kişi için daha erken işaretler (yanlış pozitif
  yönünde). Tam ölçüm için dm paketinin sınır reddini kaydetmesi gerekir
  (hassas alan). **Platform sahibinin kararı (2026-12-01):** şimdilik 5
  kabulü kalır, dm paketine dokunulmaz; pilotta yanlış alarm çıkarsa ayrı
  iş olarak yeniden değerlendirilir.
- Kimliği UUIDv7 olmayan hesap (yalnızca testler) hesap yaşı için yanlış
  sonuç verir.
- Çoklu şikâyet sinyali kişi için, kişinin içeriği hakkındaki şikâyetleri
  de sayar (`subject_user_id`).
- `discover_event_visible` artık iki işaret tablosuna bakar; bir sonraki
  değişiklik her iki koşulu da korumalıdır.
- `moderation_flags`'ın kapanmış işaretlerinin saklama süresi (ADR-0047
  "Sonuçlar") bu PR'da ele alınmadı: o tablo T-53'te değişiyor; ayrı iş.
  **Güncel hali:** aynı süre (bir yıl) seçildi; ADR-0047 "Ek: saklama ve
  hedefi kalıcı silinen işaret" (T-56).

## Değerlendirilen alternatifler

- **`moderation_flags`'ı genişletmek:** tek kuyruk, ama Keşfet etkisi, zorunlu
  tayfa ve terim kategorisi kısıtı değişmeli; T-53 ile aynı anda çakışır.
- **Olay anında (yazma transaction'ında) sayım:** her şikâyet ve ayrılmada ek
  sorgu; günlük iş yeterli ve doküman "günlük iş" diyor.
- **Hesap açılış tarihini core'a kopyalamak:** yeni olay alanı ve kişisel
  veri kopyası; UUIDv7 zaten taşıyor.
