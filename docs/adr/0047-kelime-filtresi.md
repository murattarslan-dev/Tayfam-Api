# ADR-0047: Meta veri kelime filtresi (moderation_terms, moderation_flags)

- **Durum:** Kabul edildi (2026-12-01; issue #372). Kapsam, Keşfet kuralı ve
  eşleşme türü platform sahibinin 2026-12-01 kararlarıdır (sohbette); proje
  dokümanı `tayfam/06-moderasyon-ve-topluluk.md` §2 "Kararlar".
- **Tarih:** 2026-12-01
- **İlgili:** [ADR-0012](0012-dogum-tarihi-ve-kotuye-kullanim.md) ("Kötüye
  kullanım tespiti"), [ADR-0015](0015-veritabani-rolleri.md),
  [ADR-0033](0033-kesfet-ilk-asama.md) §4 ve "Sonuçlar",
  [ADR-0035](0035-kesfet-herkese-acik-ve-demo-temizligi.md),
  [ADR-0046](0046-pilot-oncesi-sifirlama.md); issue #224.

## Bağlam

ADR-0012, tayfa adı/açıklaması ve etkinlik başlığı/açıklamasının yazıldığı
anda bir kelime listesinden geçmesini, eşleşmenin yayını engellemeyip panelde
inceleme kuyruğuna düşmesini ve listenin repoda tutulmamasını kararlaştırdı.
ADR-0033, Keşfet'te görünen etkinlik başlığının bu filtreden geçmesini pilot
öncesi şart saydı (issue #224). core'daki modüllerde `checkTerms` takılma
noktaları vardı ama tablo, normalleştirme ve panel yoktu.

## Karar

### 1. Tablolar (core, migration 00071)

- `moderation_terms`: terim (normalleştirilmiş biçim), eşleşme türü
  (`word` | `contains`), kategori (`gambling`, `drugs`, `sexual`,
  `weapons`, `other`). `(term, match)` tekildir. Kişi tutmaz; ekleyen
  platform denetim kaydındadır.
- `moderation_flags`: tayfa (zorunlu) ve isteğe bağlı etkinlik;
  `target_id = coalesce(event_id, tayfa_id)` üretilmiş kolonu; eşleşen
  kategoriler; `open` | `cleared` | `actioned`. Hedef başına **bir açık
  işaret** (kısmi tekil indeks); yeni eşleşme açık işaretin kategorilerine
  eklenir (`ON CONFLICT`). **Metnin kopyası tutulmaz**; panel hedefin güncel
  metnini gösterir. Tayfa ya da etkinlik kalıcı silinince işaret de gider
  (cascade).
- core_app (ADR-0015): terimde `DELETE` (liste panelden eklenir ve
  çıkarılır, değişmez); işarette yalnızca `categories`, `status`,
  `updated_at`, `decided_at` güncellenir.
- Pilot öncesi sıfırlama (ADR-0046): `moderation_terms` korunur (platform
  kuralı), `moderation_flags` silinir.

### 2. Normalleştirme ve eşleşme (`internal/core/app/moderation`)

- Türkçe küçük harf; işaretli Latin harfleri ve birkaç Kiril benzeri harf
  sadeleşir; harf yerine yazılan rakam/simgeler harfe döner (0→o, 1→i, 3→e,
  4→a, 5→s, @→a); görünmez biçim karakterleri ve birleşen işaretler atılır;
  başka her karakter kelime sınırıdır; tekrarlanan harfler teke iner; art
  arda tek harfli kelimeler (boşlukla ayrılmış yazım) birleşir.
- **Tam kelime** (`word`): terim normalleştirilmiş metinde ayrı kelime ya da
  çok kelimeli terimde ardışık kelimeler olarak geçer. **İçinde geçen**
  (`contains`): kelimeler birleştirilmiş metinde parça olarak geçer
  (noktalama ile bölünmüş yazım da yakalanır, yanlış pozitif artar).
  **Regex yoktur** (platform sahibinin kararı; ReDoS ve hata riski).
- Terim kaydedilirken aynı normalleştirmeden geçer; 2–64 karakter, yalnızca
  a–z ve rakam (kelimeler tek boşlukla).

### 3. Kontrol noktaları (bu aşama)

`moderation.Check` yazmanın transaction'ında çalışır, yazmayı **hiçbir
zaman reddetmez**; yalnızca veritabanı hatasında hata döner.

- Tayfa: oluşturma, ayar güncellemesi (yalnızca yazılan ad/açıklama),
  anlık tayfanın dönüştürülmesi.
- Etkinlik: oluşturma (anlık tayfanın etkinliği ve "Şimdi başlat" dahil),
  güncelleme (yalnızca yazılan başlık/açıklama), seri güncellemesi (her
  örnek), seri örneği üretimi (her yeni örnek, şablonun metniyle).
- Anlık tayfanın adı etkinliğinin başlığıdır; ayrıca kontrol edilmez.
- Yalnızca yazılan alanlar kontrol edildiği için panelin "sorun yok" dediği
  değişmemiş metin başka bir ayar değişikliğiyle yeniden işaretlenmez.
- İkinci aşama (ayrı PR): core'daki diğer `checkTerms` noktaları (soru-cevap,
  kütüphane, materyal, garaj, misafir takma adı, anket seçeneği, sorular,
  günlük, ana sayfa sayacı, soru havuzu).

### 4. Keşfet

`discover_event_visible` bir koşul alır: etkinliğin ya da tayfasının açık
işareti varsa etkinlik Keşfet'te görünmez (akış ve Keşfet'ten katılım aynı
fonksiyonu kullanır). İşaret kapanınca (sorun yok ya da işlem yapıldı)
diğer kurallar tutuyorsa yeniden görünür. Tayfa içinde her şey görünmeye
devam eder (ADR-0012: yayın engellenmez).

### 5. Panel

- `AdminService`: `ListModerationTerms`, `AddModerationTerm`,
  `RemoveModerationTerm`, `ListModerationFlags`, `DecideModerationFlag`.
  Değişiklikler gerekçe ve son 5 dakikada giriş ister (ADR-0008 katman 6).
- Kuyruk açık işaretleri eskiden yeniye (en fazla 200) gösterir: hedefin
  güncel metni, kategoriler ve metinde **şu an** eşleşen terimler.
- **Panelin gördüğü içerik genişler:** işaretli bir etkinliğin başlığı ve
  açıklaması (ADR-0012 bunları meta veri sayar; `AdminService` açıklaması
  güncellendi). Kapalı tayfanın başka içeriği görünmez.
- Denetim kaydı: terim işlemleri `moderation_term` hedefiyle **terimin
  kimliğini** yazar, terimin kendisini yazmaz; işaret kararları identity'nin
  hedef türleri arasında işaret olmadığı için işaretin tayfasını hedef
  gösterir (`tayfa`). Doğrulama sorunları terimi tekrar etmez; panelin
  yönlendirmeleri sabit kod taşır.
- Gateway sayfası `/moderasyon` ("Kelime filtresi").

## Gerekçe

- Yazma anında, aynı transaction'da kontrol: işaret ile yazma ayrı
  düşemez; ayrı bir iş ya da olay tüketicisi gerekmez.
- Hedef başına tek açık işaret kuyruğu kısa tutar; tekrar eden düzenlemeler
  kuyruğu şişirmez.
- Metnin kopyasını tutmamak, silinen ya da düzeltilen içeriğin işarette
  kalmasını önler ("tutmadığın veri çalınamaz").
- Regex yerine iki basit eşleşme türü: listeyi panelden giren platform
  sahibinin anlayabileceği ve hatayla bütün yazmaları yavaşlatamayacağı bir
  model.

## Sonuçlar

- Liste boşken hiçbir şey işaretlenmez; başlangıç listesini platform sahibi
  panelden girer (T-17).
- Her kontrol bütün listeyi okur; liste elle girilen küçük bir listedir.
  Büyürse önbellek ayrı karar olur.
- Kapanmış işaretler şimdilik silinmez (kişi ve metin tutmazlar); saklama
  süresi davranış sinyalleriyle (T-15) birlikte ele alınır.

## Değerlendirilen alternatifler

- **Yazmayı reddetmek:** ADR-0012 ile çelişir; yanlış pozitif kullanıcıyı
  cezalandırır.
- **Regex/kalıp:** daha esnek, ama ReDoS ve yanlış yazılmış kalıp riski;
  platform sahibi istemedi.
- **Okuma anında eşleştirme (Keşfet sorgusunda):** her akış isteğinde metin
  normalleştirme; panel kuyruğu yine ayrı bir kayıt isterdi.
