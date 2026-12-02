# ADR-0049: Delil dondurma (legal_holds) ve yetkili makam kaydı

- **Durum:** Önerildi (issue #378; platform sahibinin onayını bekliyor)
- **Tarih:** 2026-12-01
- **İlgili:** [ADR-0008](0008-kvkk-ve-platform-yonetimi.md),
  [ADR-0009](0009-veri-modelinin-servislere-dagilimi.md),
  [ADR-0011](0011-guvenlik-ilkesi-ihlal-varsayimi.md),
  [ADR-0012](0012-dogum-tarihi-ve-kotuye-kullanim.md) ("Delil dondurma",
  "Hukuki açık noktalar"), [ADR-0015](0015-veritabani-rolleri.md),
  [ADR-0046](0046-pilot-oncesi-sifirlama.md),
  [ADR-0047](0047-kelime-filtresi.md); proje dokümanı
  `tayfam/06-moderasyon-ve-topluluk.md` §5 "Delil ve yetkili makama
  bildirim".

## Bağlam

ADR-0012, çocuk güvenliği, gerçek şiddet tehdidi ve suç şüphesi içeren
şikâyetlerde içeriğin silinmeyip dondurulmasını (`legal_hold`) ve en uzun
saklama süresi ile yetkili makama bildirim sürecinin hukukçuyla
belirlenmesini kararlaştırdı. Proje dokümanı §5 süreci yazar: tetikleyici,
dondur, durdur (gizle, gerekirse askıya al), bildir (112, BTK İhbar Web /
Alo 141, Cumhuriyet Başsavcılığı), kaydet (kurum, tarih, başvuru no), resmi
talepte yalnızca istenen veriyi ver ve teslimi kaydet. Hukukçu görüşmesi
yapılmayacak; saklama süresi yapılandırılabilir ve makul bir varsayılanla
başlar.

Bugün delil üç yoldan kaybolabilir: yazar içeriği siler ve 30 gün sonra
kalıcı silme işi satırı (ve dosyasını) götürür; yazar hesabını siler ve
hesap silme bazı içerikleri (günlük kaydı, albüm fotoğrafı, etkinlik
sorusu, garaj aracı) ve dosyalarını hemen kalıcı siler; şikâyet kaydı
çözüldükten 1 yıl sonra silinir (birebir mesaj delili ve kanal mesajının
kopyası şikâyetin içindedir).

## Karar

### 1. Tablolar (core, migration 00074)

- `legal_holds`: hedef (`tayfa`, `report` ya da şikâyet hedefi olan core
  içerik türleri), `tayfa_id`, `parent_id` (hedefi cascade ile götürecek
  üst kayıt: cevabın sorusu; günlük kaydının, albüm fotoğrafının ve etkinlik
  sorusunun etkinliği), `report_id`, kategori (`child_safety`, `violence`,
  `crime`, `authority_request`, `other`), kaynak (`report` | `panel`),
  `expires_at`, `released_at`, `release_kind` (`panel` | `expired`). Hedef
  başına bir açık bekletme. **Kişi ve metin tutmaz**: koyan, uzatan,
  kaldıran ve gerekçe platform denetim kaydındadır.
- `legal_hold_notices`: tür (`report` bildirim, `request` resmi talep,
  `delivery` teslim), kurum (`emergency` 112, `btk`, `prosecutor`, `police`,
  `gendarmerie`, `court`, `other`), tarih, isteğe bağlı başvuru/dosya no (en
  fazla 100 karakter, tek satır; panel "kişi adı yazmayın" der).
- core_app: bekletmede yalnızca `expires_at`, `released_at`, `release_kind`
  güncellenir; biten bekletme silinir (bildirimler cascade ile). Bildirim
  kaydı değişmez.
- Pilot öncesi sıfırlama (ADR-0046): iki tablo da silinir (pilot öncesi
  gerçek kullanıcı yoktur).

### 2. Etki: tek kontrol, `legal_hold_blocks(x, tayfa)`

Açık bekletmenin hedefi, tayfası, üst kaydı ya da şikâyeti olan satır ve
bütünüyle dondurulmuş tayfanın içeriği:

- 30 günlük kalıcı silmede atlanır (tayfa ve bütün içerik adımları,
  kütüphane kalemi dahil). Tayfa, içinde bekletmedeki bir şey varken kalıcı
  silinmez: cascade onu da götürürdü.
- Hesap silmedeki kalıcı silmelerde (günlük kaydı, etkinlik sorusu, garaj
  aracı, albüm fotoğrafı) ve kişinin dosyalarının silme kuyruğuna
  alınmasında atlanır. Yazar adı/kimliği alanlarının boşaltılması aynen
  sürer; bekletmedeki şikâyette **hakkında şikâyet edilen kişinin kimliği
  (UUID) kalır**, şikâyet edenin bağı yine boşalır.
- Çözülmüş şikâyetin 1 yıllık silinmesinde atlanır.

Bekletme içeriği **gizlemez** ve düzenlemeyi engellemez: gizleme panelin
şikâyet kararıyla ("kaldır", soft delete) yapılır; soft delete artık kalıcı
silmeye götürmez.

### 3. Kendiliğinden bekletme

`child_safety` ve `violence` gerekçeli şikâyet oluşturulurken aynı
transaction'da hedefine bekletme konur: core'da satırı olan içerik,
tayfa şikâyetinde tayfanın tamamı, öbür durumlarda (kullanıcı, birebir ve
kanal mesajı) şikâyet kaydının kendisi. Denetim kaydı ve olay yazılmaz
(şikâyetin `report.created` olayı yeter; tayfa yöneticileri hiçbir şey
görmez). Suç şüphesi gerekçeleri (`drugs`, `illegal_trade`, `gambling`)
çoğunlukla suç değildir; panelden bakıldıktan sonra konur.

### 4. Süre

Varsayılan **365 gün** (`LEGAL_HOLD_DAYS`, 1–3650). Panel bekletme
koyarken başka süre seçebilir, sonradan bugünden itibaren yeni süre
verebilir. Süresi dolan bekletmeyi saklama işi kendiliğinden kaldırır;
korunan şey silinmişse bir sonraki kalıcı silme turunda gider. Biten
bekletme ve bildirim kayıtları bitişten 1 yıl sonra silinir.

### 5. Panel

- `AdminService`: `ListLegalHolds`, `PlaceLegalHold` (şikâyetten ya da
  tayfaya), `ExtendLegalHold`, `ReleaseLegalHold`, `AddLegalHoldNotice`.
  Değişiklikler gerekçe ve son 5 dakikada giriş ister.
- Denetim kaydı: `legal_hold.place|extend|release|authority_report`; hedef
  bekletmenin şikâyeti, yoksa tayfası (identity'nin hedef türleri
  bekletmeyi bilmez). Kurum, tarih ve başvuru no core'daki bildirim
  kaydındadır; identity'nin kaydı işlemi, kişiyi, hedefi ve gerekçeyi
  tutar.
- Sayfa `/delil`; şikâyet ve tayfa sayfalarında "Delil dondur" formu.

## Proje dokümanından sapmalar (platform sahibinin onayı gerekir)

- **Şifreli kopya yok.** §5 "içeriğin şifreli kopyası" der. Bu aşamada
  kopya alınmaz; satırın ve dosyasının kendisi silinmekten korunur. Kopya,
  yeni bir şifreleme anahtarı (secret, SOPS) ve her içerik türü için ayrı
  dönüştürme ister; içerik düzenlenirse delilin değişmesi riskine karşı
  ayrı iş olarak önerilir.
- **Kurum, tarih ve başvuru no platform denetim kaydında değil**, core'daki
  bildirim kaydında. Denetim kaydına taşımak identity'nin
  `RecordPlatformAudit` sözleşmesine meta veri alanı eklemeyi gerektirir.
- **Hesap düzeyinde bekletme yok.** Hesap silme identity'de kişisel veriyi
  hemen temizler; bekletmedeki bir şikâyetin kişisi için identity'de neyin
  (ör. giriş hesabı bağı) saklanacağı KVKK açısından platform sahibinin
  kararıdır. Bu aşamada core yalnızca kişinin kimliğini bekletmedeki
  şikâyette tutar.
- chat'teki kanal mesajı için ayrı bekletme yok: kanal mesajı şikâyeti
  mesajın kopyasını zaten tutar ve şikâyet bekletmeyle korunur.

## Gerekçe

- Tek SQL fonksiyonu, silme yapan her sorgunun aynı kuralı uygulamasını
  sağlar; yeni bir silme yolu eklenince tek satırlık koşul yeter.
- Kopya yerine yerinde koruma: "tutmadığın veri çalınamaz"; bekletme ek
  kişisel veri üretmez.
- Kendiliğinden bekletme, şikâyetle silme arasında yarış bırakmaz: yazar
  şikâyetten hemen sonra içeriği ya da hesabını silse de delil kalır.

## Sonuçlar

- Bekletmedeki içerik ve dosyası süre boyunca depolamada kalır.
- Şikâyet sahte de olsa çocuk güvenliği ve şiddet şikâyetinin hedefi 365
  gün kalıcı silinmez; platform bekletmeyi kaldırabilir.
- Yeni bir kalıcı silme yolu ekleyen her iş `legal_hold_blocks` koşulunu
  eklemelidir.

## Değerlendirilen alternatifler

- **Şifreli kopya (proje dokümanı):** yazarın düzenlemesine karşı da korur,
  ama anahtar yönetimi ve tür başına dönüştürme ister; ikinci aşamaya
  bırakıldı.
- **Bekletmeyi içerik tablolarında kolon olarak tutmak:** her tabloya
  migration ve her silme sorgusuna ayrı koşul; tek tablo ve tek fonksiyon
  daha az yer değiştirir.
