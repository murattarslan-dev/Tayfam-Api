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
- İkinci aşama: aşağıdaki "Ek: ikinci aşama".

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
  süresi davranış sinyalleriyle (T-15) birlikte ele alınır. **Güncel hali:**
  aşağıdaki "Ek: saklama ve hedefi kalıcı silinen işaret" (bir yıl).

## Ek: ikinci aşama (2026-12-01; issue #372, migration 00072)

Platform sahibinin 2026-12-01 kararı (proje dokümanı
`tayfam/06-moderasyon-ve-topluluk.md` §2): tayfa içeriğindeki eşleşme,
**sistemin o içeriği şikâyet etmesi gibi** işler; panel eşleşen içeriğin
metnini görür (şikâyet edilen öğe gibi). "Panel içeriği yalnızca şikâyet
edilince görür" kuralı genişlemiş sayılmaz. Keşfet'e etkisi yoktur.

### Kontrol noktaları

core'daki diğer serbest metinler yazıldıkları transaction'da, satır
yazıldıktan sonra `moderation.Check`'ten geçer; yazma yine hiçbir zaman
reddedilmez. Daha önce doğrulama fonksiyonlarındaki boş `checkTerms`
noktaları kaldırıldı.

| Hedef türü | Metin | Bağlam |
|---|---|---|
| `question` | başlık, gövde (Soru-Cevap ve soru havuzu) | tayfa |
| `answer` | gövde (Soru-Cevap ve soru havuzu) | tayfa |
| `library_item` | ad, not | tayfa |
| `material` | başlık, bağlantı | tayfa |
| `daily_item` | metin, söyleyen/kaynak | tayfa |
| `home_countdown` | geri sayım başlığı | tayfa (hedef kimliği tayfanınki) |
| `event_guest` | misafir takma adı | tayfa, etkinlik |
| `event_vote_option` | serbest oylama seçeneği | tayfa, etkinlik |
| `event_question` | etkinlik sorusu | tayfa, etkinlik |
| `garage_vehicle` | marka, model, renk, not | yok (kişinin) |

Bütün öğeyi yeniden yazan güncellemelerde yalnızca **değişen** metinler
kontrol edilir (`moderation.Changed`): ilk aşamadaki kural gibi, panelin
"sorun yok" dediği metin başka bir alan değişince yeniden işaretlenmez.
Soru-Cevap'ın serbest etiketleri ve anket (poll) seçenekleri bu aşamada
yoktur (görev tanımındaki listede değillerdi). **Güncel hali:** aşağıdaki
"Ek: anket seçenekleri ve Soru-Cevap etiketleri" (T-59).

### Tablo (core, migration 00072)

- `moderation_flags.target_type` eklendi; `target_id` üretilmiş kolon
  olmaktan çıktı (yeni türlerde hedef kendi tablosundaki satır). Mevcut
  işaretler `tayfa`/`event` olarak taşındı. Hedef başına bir açık işaret
  kuralı `(target_type, target_id)` üzerindendir: ana sayfa geri sayımının
  satır kimliği yoktur, hedefi tayfanın kimliğidir ve türü ayırır.
- `tayfa_id` boş olabilir: yalnızca garaj aracında (CHECK). Etkinlik
  bileşenlerinde `event_id` zorunludur; tayfa ya da etkinlik kalıcı silinince
  işaret cascade ile gider. Yeni türlerin tablolarına foreign key yoktur
  (çok biçimli hedef): hedefi tek başına kalıcı silinen işaret (ör. hesabı
  silinen kişinin garaj aracı) panelde "içerik artık yok" diye görünür ve
  kapatılır.
- `discover_event_visible` yalnızca `tayfa` ve `event` türündeki açık
  işaretlere bakar (geri sayımın hedef kimliği tayfanınki olduğu için açıkça
  yazıldı).
- Kişi tutan kolon ve metin kopyası eklenmedi.

### Panel

- `ModerationFlag`'e `target_type`, `target_id`, `texts` (alan alan güncel
  metin), `target_deleted` ve garaj aracı için `user_id` (sahibi) eklendi
  (geriye uyumlu). Kuyruk hedef türüne göre metni gösterir; "şu an eşleşen"
  terimler bu metinden hesaplanır. Metin, tek bir sorgunun
  (`AdminModerationTargetTexts`) türe göre kimlik listeleriyle okunur.
- `AdminService` açıklaması: panelin gördüğü içerik, işaretlenen öğenin
  metni kadar genişledi (şikâyet edilen öğe gibi).
- Denetim kaydı: kararın hedefi işaretin tayfasıdır; garaj aracında aracın
  sahibi (`user`), aracı kalıcı silinmişse hedefsiz kayıt. identity'nin hedef
  türleri değişmedi.
- Platform yöneticisinin işaretlenen öğeyi panelden doğrudan kaldırma yolu
  yoktur; "İşlem yapıldı" için tayfayı askıya alma, kullanıcı yaptırımı gibi
  mevcut araçlar kullanılır.

## Ek: saklama ve hedefi kalıcı silinen işaret (2026-12-02; issue #395, migration 00076)

### Saklama süresi

Kapanmış işaret (`cleared`, `actioned`, `target_gone`) kararından
(`decided_at`) **bir yıl** sonra günlük saklama işiyle (`ExpireRecords` →
`ExpireModerationFlags`) silinir: davranış işaretleriyle (ADR-0048) aynı
süre. Açık işaret süreyle silinmez. İşaret kişi ve metin tutmaz; bir yıl,
aynı hedef için geçmiş kararların panelde ve denetim kaydında birlikte
okunabileceği süredir (denetim kaydı da bir yıl tutulur). core_app işarette
`DELETE` alır (yalnızca bu iş siler).

### Hedefi kalıcı silinen açık işaret

İkinci aşamanın türlerinin (soru, cevap, kütüphane kalemi, materyal, garaj
aracı, misafir, oylama seçeneği, etkinlik sorusu, günlük, ana sayfa geri
sayımı) tablolarına foreign key yoktur; hedefi kalıcı silinen açık işaret
(ör. hesabı silinen kişinin garaj aracı) panelde elle kapatılmak zorundaydı.
Artık aynı günlük iş, satırı kalmamış hedefin açık işaretini
**`target_gone`** durumuyla kapatır (`decided_at` = iş zamanı); bir yıl sonra
öbür kapanmış işaretler gibi silinir. Tayfa ve etkinlik işaretleri zaten
cascade ile gider. Yalnızca silinmiş (soft delete) hedef hâlâ satırıyla
durduğu için kuyrukta kalır ("Silindi"); 30 günlük kalıcı silmeden sonraki
ilk çalışmada kapanır. Denetim kaydı yazılmaz: kapanış bir panel kararı
değildir ve hedefin kişisi ya da tayfası bilinmeyebilir.

**Neden yeni durum, `cleared` değil:** `cleared` panelin "sorun yok"
kararıdır; kimse içeriğe bakmadan kapanan işaretin bu kararla karışması
kaydı yanıltır. Kapalı durum listesine tek değer eklenir (CHECK); her
okuma zaten yalnızca `open`'a baktığı için (kuyruk, tekil açık işaret,
Keşfet) başka değişiklik gerekmez. `DecideModerationFlag` yalnızca açık
işareti kapatır; sözleşme (`ModerationDecision`) değişmez.

### Yasal bekletme

`legal_hold_blocks` (ADR-0049) hedef için (hedefin kendisi, etkinliği ya da
tayfası) doğru dönerse işaret ne silinir ne kendiliğinden kapanır: bekletme
sürdükçe kuyrukta ya da kapalı haliyle kalır, bekletme bitince sonraki
çalışmada işlenir.

### Panel sözleşmesi

`api/openapi/admin.yaml`'a #373'ten eksik kalan `/moderasyon` yolları
(sayfa, terim ekleme ve kaldırma, işaret kararı) ve şikâyet fotoğrafı
yönlendirmeleri (`/sikayetler/{id}/kanit-fotografi`, `/mesaj-fotografi`)
eklendi. Sözleşme testi artık iki yönlüdür: yönlendiricinin kaydettiği her
sayfa ve değişiklik sözleşmede de bulunmalıdır.

## Ek: anket seçenekleri ve Soru-Cevap etiketleri (2026-12-16; issue #416, T-59, migration 00078)

İkinci aşamanın dışında kalan iki serbest metin aynı kuralla eklendi:
yazıldıkları transaction'da `moderation.Check`, eşleşme yazmayı reddetmez,
işaret panel kuyruğuna düşer, Keşfet'e etkisi yoktur.

| Hedef türü | Metin | Bağlam | Ne zaman |
|---|---|---|---|
| `poll` | tayfa anketinin seçenekleri (hedef anketin kendisi) | tayfa | anket açılırken |
| `tag` | Soru-Cevap etiketinin adı | tayfa | etiket ilk oluşturulurken (yeni soru ya da düzenleme) |

- **Anket:** açıldıktan sonra değişmez; bütün seçenekleri tek işarettir
  (`target_id` = anket). Anketin isteğe bağlı etkinlik bağlantısı işarete
  bağlam olarak yazılmaz (`event_id` boş): etkinlik kalıcı silinince
  bağlantı boşalır, anket kalır. Panel seçenekleri sırasıyla `option`
  alanı olarak gösterir; silinmiş anket "Silindi" görünür. Anketin
  **sorusu** kontrol edilmez (görev tanımı yalnızca seçenekleri sayar; açık
  soru olarak platform sahibine bırakıldı).
- **Etiket:** adı değişmez; yalnızca yeni oluşturulan etiket kontrol edilir,
  var olan etiketin başka soruda kullanılması yeniden işaretlemez (ilk
  aşamadaki "yalnızca yazılan metin" kuralı). Panel adını `name` alanı
  olarak gösterir. Etiket kalıcı silinir (moderatör `DeleteTag`); açık
  işareti bir sonraki günlük çalışmada `target_gone` olur.
- **Tablo:** `moderation_flags_target_type` CHECK'ine `poll` ve `tag`
  eklendi; `moderation_flags_target` CHECK'inin "tayfa zorunlu, etkinlik
  yok" kolu ikisine de uyar. Foreign key yoktur (çok biçimli hedef); tayfa
  kalıcı silinince cascade, hedef tek başına silinince `target_gone`
  (yukarıdaki saklama eki). Kişi ve metin kopyası tutulmaz.
- **Panel:** `ModerationTargetType`'a `POLL` ve `TAG` eklendi (geriye
  uyumlu). Kararın denetim kaydı işaretin tayfasını hedef gösterir. Panel
  arayüzü yalnızca Türkçedir; istemciye yeni metin gerekmez.

## Değerlendirilen alternatifler

- **Yazmayı reddetmek:** ADR-0012 ile çelişir; yanlış pozitif kullanıcıyı
  cezalandırır.
- **Regex/kalıp:** daha esnek, ama ReDoS ve yanlış yazılmış kalıp riski;
  platform sahibi istemedi.
- **İkinci aşamada her tür için ayrı nullable foreign key kolonu:** kalıcı
  silmede cascade sağlardı, ama on kolon ve her yeni türde migration
  demekti; çok biçimli hedef + kapatılabilir "içerik yok" işareti seçildi.
- **Hedefi kalıcı silinince her silme yolunda işareti kapatmak (trigger ya
  da sorgu):** anında olur, ama on tablo ve her yeni silme yolu takılma
  noktası ister. Günlük işte tek sorgu seçildi; gecikme en fazla bir gün ve
  işaret bu sürede zaten "Silindi" olarak görünür.
- **Okuma anında eşleştirme (Keşfet sorgusunda):** her akış isteğinde metin
  normalleştirme; panel kuyruğu yine ayrı bir kayıt isterdi.
