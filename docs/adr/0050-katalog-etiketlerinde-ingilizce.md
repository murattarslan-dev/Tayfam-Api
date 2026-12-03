# ADR-0050: Katalog etiketlerinde İngilizce

- **Durum:** Kabul edildi (platform sahibi, 2026-12-02, sohbette; issue #387).
  Bkz. sondaki "Kararlar".
- **Tarih:** 2026-12-02
- **Karar veren:** Ürün kararı platform sahibinindir (2026-12-02, sohbette:
  "Katalog isimlerinin İngilizce karşılıklarını da objelerin içine ekle.
  Dil tr ise Türkçe ismi, en ise İngilizce ismi görünür olsun."). Bu ADR
  onun mimariye taşınmasıdır.
- **İlgili:** [ADR-0025](0025-etkinlik-turu-katalogu-ve-bilesenler.md) §2,
  §3, §7, §8; [ADR-0040](0040-tayfa-modulleri-v3.md) §5;
  [ADR-0042](0042-katalog-degisikligi-olayi.md) §5, §6;
  [ADR-0043](0043-ders-konu-alan-turu.md); Tayfam-App ADR-0035 (tr + en);
  proje dokümanları `tayfam/07-platform-yonetim-paneli.md`,
  `tayfam/08-veri-modeli.md`, `tayfam/10-faz-3-katalog-ve-bilesenler.md`.
- **Değiştirdiği:** ADR-0025 §2'deki "eski sürüm satırı değişmez" kuralına
  bu migration için tek seferlik bir istisna (§2 aşağıda); ADR-0025 §3'teki
  `labels` kuralı (`tr` zorunlu) kayıtta `tr` + `en` zorunlu olur.

## Bağlam

Uygulama tr + en çift dillidir (Tayfam-App ADR-0035). Arayüz metinleri
istemcinin çeviri dosyalarındadır; katalogdaki tür, ilgi alanı, alan,
bileşen, seçenek, rozet, ders/konu ve ön ayar adları ise platform sahibinin
yazdığı içeriktir ve sunucudan `labels` (dil → metin) olarak gelir
(ADR-0025 §8). İstemci etkin dili, yoksa `tr`'yi gösterir. Katalogdaki
etiketlerin hepsi yalnızca Türkçeydi (yazboz ön ayarları dışında; onlar
00045/00070'ten beri `en` taşıyordu).

`labels` zaten bir haritadır: yeni dil eklemek sözleşmeyi bozmaz. Açık
sorular: mevcut kayıtlar nasıl güncellenir (tür sürümleri değişmez kabul
ediliyordu), `en` zorunlu mu olur, istemciler değişikliği nasıl öğrenir.

## Karar

### 1. Her etiket `tr` ve `en` taşır

Kataloğun her `labels` haritası `tr` ve `en` taşır:

- `catalog_interests.labels`, `catalog_badges.labels`,
  `catalog_study_tags.labels` (düzey, ders, konu, "Diğer"),
  `catalog_score_presets.labels`;
- `catalog_event_types` ve `catalog_event_type_versions`: `labels` ve
  `definition` içindeki her `labels` (alan, bileşen, günlük alanı) ile
  `option_labels.<seçenek>`.

**Kayıtta zorunlu.** Panelden kaydedilen ya da önizlenen (`validate_only`)
her kayıtta `tr` ve `en` zorunludur:

- core: `catalog.CheckWriteLabels` kaydın kendi adlarını,
  `definition.ParseStrict` tür tanımının kapalı şemasındaki bütün iç içe
  etiketleri denetler (16 KiB sınırı ve diğer kurallar aynı). Eksik `en`
  `labels` ya da `definition` alanında bir problem olarak döner.
- Veritabanı: altı `labels` sütununa boş olmayan `en` CHECK'i (ikinci
  savunma hattı). Tanım içindeki etiketler için CHECK yoktur (jsonb'nin
  derinliği; Go'daki kapalı şema denetler).
- Okuma tarafı (katalog yükleme, `definition.Parse`, `catalog.CheckLabels`)
  yalnızca `tr` ister; okuma eskisi kadar hoşgörülü kalır, okunamayan bir
  satır kataloğu düşürmez.
- Yeni bir düzey ya da dersin kendiliğinden eklenen "Diğer" etiketi
  `{"tr": "Diğer", "en": "Other"}` olur.
- Panel formunda adlar Türkçe ve İngilizce iki ayrı giriştir (JSON yerine);
  listelerde iki dil yan yana görünür. Form yalnızca `tr` ve `en` taşır;
  üçüncü bir dil eklenecekse form ve bu ADR birlikte değişir.

### 2. Migration (core 00075): yerinde güncelleme, yeni tür sürümü yok

`00075_catalog_labels_en.sql` var olan satırları yerinde günceller: her
etiket haritasına `en` eklenir, `tr` ve tanımın geri kalanı aynı kalır.

**Yeni tür sürümü açılmaz.** ADR-0025 §2'ye göre her tür değişikliği yeni
sürüm açar ve eski sürüm satırı değişmez: etkinlik oluşturulduğu tanımla
doğrulanır ve gösterilir. Çeviri bu kuralın korumak istediği şeyi
değiştirmez: alan, seçenek, bileşen ve parametreler aynıdır, eski
etkinliklerin verisi aynı tanımla doğrulanır. Yeni sürüm açmak ise 65
türün her birine anlamı aynı ikinci bir satır ekler ve eski sürümle
açılmış etkinlikler İngilizce adsız kalırdı. Bu yüzden:

- güncel satırlar (`catalog_event_types`) ve bütün sürüm satırları
  (`catalog_event_type_versions`) aynı çeviriyle güncellenir;
- bu, "sürüm satırı değişmez" kuralının bilinçli ve tek istisnasıdır;
  core_app'in sürüm tablosunda hâlâ UPDATE yetkisi yoktur (migration owner
  rolüyle çalışır), panelden yapılan ad değişikliği eskisi gibi yeni sürüm
  açar;
- migration testi, `en` dışında hiçbir şeyin değişmediğini (`en`'i
  silinmiş tanım = eski tanım) sabitler.

**Çeviri sözlüğü.** Migration'da Türkçe metin → İngilizce bir sözlük
vardır (402 metin). Aynı Türkçe metnin bağlama göre farklı karşılığı
olduğunda tür anahtarı (ya da ilgi alanları) başına üstüne yazılır:
ilgi alanında "Spor/Kitap/Oyun" Sports/Books/Games, alan ve seçenekte
Sport/Book/Game; koşuda "Tür" Type ve "Süre" Time, balık ve kuşta "Tür"
Species; tırmanışta "Derece" Grade, sıralamada Ranking; sanat atölyesinde
"Dal" Craft ve "Malzeme listesi" Materials list. Sözlükte olmayan bir
metin (seed'den sonra panelden eklenmiş kayıt) Türkçe metniyle `en` alır;
CHECK'ler bu yüzden geçer, platform sahibi panelden düzeltir. Var olan `en`
(ön ayarlar) değişmez.

Sözlük kuralları (Tayfam-App ADR-0035 ile aynı): kısa, doğal İngilizce;
"tayfa" çevrilmez; Keşfet → Discover, Katılım → RSVP, Yazboz → Scoreboard,
konvoy → convoy, kamp → camping, doğa yürüyüşü → hiking, balık avı →
fishing, klasik otomobil → classic cars. Türkiye'ye özgü sınav ve ders
adları (LGS, YKS, TYT, AYT, YDS, Servet-i Fünun, Tanzimat) olduğu gibi
kalır; okul dersleri ve konular İngilizce karşılığıyla yazılır. LGS ve YDS
İngilizce konuları zaten İngilizcedir.

**Geri alma.** Down CHECK'leri kaldırır ve ön ayarlar dışındaki bütün
etiketlerden `en`'i siler; `catalog_version` bir artar. Uygulama kodu da
birlikte geri alınmalıdır.

### 3. Sürüm ve olay

Migration `catalog_meta.catalog_version`'ı bir artırır. Bu iki şeyi
tetikler, ikisi de mevcut mekanizmadır:

- `GET /v1/catalog` ve tür sürümü uçlarının `ETag`'i `catalog_version`'dır
  (`Cache-Control: private, no-cache`); istemciler bir sonraki açılışta
  yeni etiketleri çeker.
- Migration'dan olay yazılmaz (outbox satırı uygulamanın işidir); core'un
  catalog-publish işi (`catalog.PublishDue`) sürümün son yayınlanandan
  büyük olduğunu görür ve `catalog.changed`'i yayınlar (ADR-0042 §5).
  Olayın yükünde ad yoktur (anahtar ve durum); identity'nin ilgi alanı
  kopyası yalnızca yansıttığı sürümü günceller. Eşlenik identity
  migration'ı gerekmez (ADR-0042 §6).

### 4. Sözleşme

Alan zaten bir harita olduğu için geriye uyumludur. OpenAPI'de
`CatalogLabels` ve `GET /v1/catalog` açıklaması "`tr` ve `en` her zaman
vardır" olur; proto'da `CatalogInterest`, `CatalogEventType`,
`CatalogStudyTag`, `CatalogBadge`, `AdminCatalogScorePreset` ve
`ScorePreset` yorumları aynı şeyi söyler.

## Sonuçlar

- İstemci, katalog içeriğini kullanıcının diliyle gösterir; `tr` yedektir.
- Panelde her yeni kayıt iki dil ister; platform sahibinin işi bir giriş
  artar.
- Sürüm satırlarının değişmezliği artık "anlam değişmez" olarak okunur:
  çeviri dışında sürüm satırı değişmez. Yeni bir dil eklemek aynı yolu
  (yerinde güncelleme + ADR) izler.

## Kararlar

- **2026-12-02, platform sahibi (sohbette):** Katalog çevirisinin yeni tür
  sürümü açılmadan, `00075` ile yerinde yapılması (§2'deki tek seferlik
  istisna) onaylandı. Onay, "claude.md dahil herşeyi dev ve main ile
  birleştir" talimatıyla birlikte geldi; değişiklik `dev`'e ve sürüm PR'ıyla
  `main`'e birleşti, v0.1.18 ile prod'dadır.
- **Kalan iş (T-66, issue #394):** Seed'den sonra panelden eklenmiş ve 00075
  sözlüğünde olmayan bir kayıt varsa `en`'i Türkçe metnin kopyası olarak
  kaldı (§2). Prod verisine oturumların erişimi olmadığı için bu kayıtlar
  panelde bulunur: katalog sayfasındaki listelerde `en` metni `tr` ile aynı
  olan (ya da `en`'i boş) kayıt "İngilizcesi eksik olabilir" işaretiyle
  görünür; türlerde tanım içindeki alan, bileşen ve seçenek etiketlerine de
  bakılır. Sayfanın başındaki liste kaydı ve Türkçe adı gösterir, platform
  sahibi kaydı açıp düzeltir. İşaret yalnızca bir uyarıdır: iki dilde
  bilinçli olarak aynı kalan adlar (Yoga, Padel, LGS, Tanzimat; sözlükte
  39 tane) da listelenir.
