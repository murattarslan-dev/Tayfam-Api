# ADR-0006: Dağıtım ve ortamlar

- **Durum:** Kabul edildi
- **Tarih:** 2026-11-07
- **Revizyon:** 2026-11-07, kurulum sırasında öğrenilenlerle güncellendi: ev
  sunucusu Hyper-V VM yerine WSL2 (4 GB), alan adları tek seviye
  (`api-dev.tayfam.app`), cloudflared HTTP/2 kullanır, web istemcisi
  `tayfam.app`'tedir, ev cluster'ının gözlem verileri Grafana Cloud'a gider.
- **Revizyon:** 2026-11-10, 2. aşamaya geçiş: prod Türkiye'deki bir KVM
  VDS'e hazırlanıyor; yedekler pilot öncesi şart, `admin.tayfam.app` prod'a
  taşındı, gözlem stack'i bellek yetmezse Grafana Cloud'da kalır (bkz.
  "2. aşamaya geçiş").
- **Revizyon:** 2026-11-10, web istemcisi yok
  ([ADR-0017](0017-yalnizca-mobil-istemci.md)): `tayfam.app` tanıtım ve
  link karşılama sayfasıdır; web derlemesi yayınlanmaz.
- **Revizyon:** 2026-11-16, dal modeli
  ([ADR-0034](0034-dev-main-dal-modeli-ve-otomatik-surum.md)): iş PR'ları
  `dev` dalına birleşir ve hiçbir yere dağıtılmaz; `main` prod'dur. `main`'e
  her birleşmede önce dev ortamı (`dev` artifact'ı), ardından otomatik atılan
  `vX.Y.Z` etiketiyle prod yayınlanır. Aşağıdaki "main'e giren her commit"
  ifadeleri artık sürüm PR'larının merge commit'leri demektir. prod imza
  kimliği (`prod.yml@refs/tags/v*`) ve `deploy/clusters/` değişmedi.
- **Karar veren:** Murat Arslan
- **İlgili:** [ADR-0001](0001-mikroservis-mimarisi.md), [ADR-0002](0002-servis-sinirlari-ve-veri-sahipligi.md), [ADR-0004](0004-kimlik-dogrulama-ve-yetkilendirme.md)

## Bağlam

Servisler Kubernetes üzerinde çalışacak (ADR-0001). Henüz bir VPS yok ve
gerçek kullanıcılar yok. Bütçe düşük tutulmalı, ama ileride kişisel verileri
Türkiye'deki bir VPS'te barındırmak hedefleniyor. Kurulum, tek bir node'dan
başka bir node'a kod ve manifest değişmeden taşınabilmeli.

## Karar

### İki aşamalı barındırma

| Aşama | Nerede | Ne çalışır |
|-------|--------|-----------|
| **1. Ev** | Murat'ın Windows bilgisayarında WSL2 (Ubuntu 22.04, 4 vCPU, 4 GB) | `dev` ortamı. Gerekirse küçük bir pilot için `prod`. |
| **2. VPS** | Türkiye lokasyonlu, KVM tabanlı bir VPS | `prod`. `dev` evdeki WSL'de kalır. |

- Her makine ayrı, tek node'lu bir **k3s** cluster'ıdır.
- Ev kurulumunda WSL'de systemd açıktır, k3s servis olarak çalışır. WSL'in
  Windows'a girişte açılması ve açık kalması bir Görev Zamanlayıcı göreviyle
  sağlanır (`docs/runbooks/ev-cluster-kurulumu.md`).
- 2. aşamaya geçmek için yeni node'a k3s ve Flux kurulup aynı repoya
  bağlanır; Postgres yedekten geri yüklenir.
- Gerçek kullanıcı verisi taşıyan `prod`, 2. aşamadan itibaren yalnızca VPS'te
  çalışır.

### Cluster

- k3s, varsayılan ingress (Traefik) ve yük dengeleyici (servicelb) kapalı
  olarak kurulur; dış trafik Cloudflare Tunnel ile gelir.
- Her ortam kendi namespace'indedir: `tayfam-dev`, `tayfam-prod`. Altyapı
  bileşenleri kendi namespace'lerindedir (`flux-system`, `cnpg-system`,
  `observability`).
- Her pod'un CPU ve bellek istekleri (requests) ve limitleri tanımlıdır.

### Dış trafik

- Cluster içinde çalışan **cloudflared**, Cloudflare Tunnel üzerinden gelen
  trafiği yalnızca gateway servisine iletir. Makinede SSH dışında açık port
  yoktur; ev bağlantısında modemde port açılmaz.
- Alan adları: `api.tayfam.app` (prod), `api-dev.tayfam.app` (dev). Platform
  yönetim paneli `admin.tayfam.app` üzerindendir (ADR-0008).
- **Alt alan adları tek seviyelidir** (`api-dev`, `cdn-dev`; `api.dev` değil).
  Cloudflare'in ücretsiz sertifikası yalnızca `*.tayfam.app`'i kapsar; iki
  seviyeli adlar HTTPS ile çalışmaz.
- cloudflared **HTTP/2** protokolüyle bağlanır (`--protocol http2`). Ev
  ağında QUIC (UDP 7844) engellidir; VPS'te de aynı ayar kullanılır.
- dev alan adı, gateway kurulduktan sonra Cloudflare Access ile korunur;
  yalnızca Murat ve test cihazları erişebilir.
- `tayfam.app` (tanıtım ve link karşılama sayfası) Cloudflare Pages'te
  barındırılır; bu cluster'ın kapsamı dışındadır. Flutter web derlemesi
  yayınlanmaz (ADR-0017).

### Postgres

- **CloudNativePG** operatörü kullanılır. Her ortamda tek instance'lı bir
  Postgres cluster'ı vardır; içinde servis başına veritabanı ve kullanıcı
  bulunur (ADR-0002).
- Postgres image'ı **PostGIS** içerir (konum sorguları, veri modeli v13).
  *Güncelleme 2026-11-13:* 2026-11-09 kararıyla şema PostGIS kullanmıyor
  (konumlar enlem/boylam sütunları ve `jsonb` rota; Notion Veri Modeli v15).
  Image ve `postgis` uzantısı Faz 2 Keşfet (yakındaki tayfalar) için
  yerinde bırakıldı; kaldırmak ayrı bir karardır.
  Veritabanları **ICU `tr-TR`** yerel ayarıyla oluşturulur; Türkçe büyük/küçük
  harf dönüşümleri ("İ" ↔ "i", "I" ↔ "ı") doğru çalışır.
- Yedekler Barman Cloud ile Cloudflare R2'ye alınır: sürekli WAL arşivi ve
  günlük tam yedek, 30 gün saklama. Her ortamın yedek bucket'ı ayrıdır.
  *Güncelleme 2026-12-29:* bunun yerine günlük şifreli `pg_dump`
  ([ADR-0052](0052-gunluk-veritabani-yedegi.md)).
- Geri yükleme en az bir kez dev ortamında denenir ve adımları runbook'a
  yazılır.

### Image'lar ve dağıtım

- GitHub Actions her servis için container image'ı derler ve **GHCR**'a
  gönderir. Image'lar commit SHA'sı ile etiketlenir ve public'tir (repo public,
  image'larda gizli bilgi yoktur).
- Manifestler `deploy/` altında **Kustomize** ile tutulur: ortak `base`,
  ortama özel `apps/dev` ve `apps/prod`. Cluster'ların Flux tanımları
  `deploy/clusters/<cluster>/` altındadır.
- **Flux** her cluster'da çalışır ve kaynağı kendisi çeker. GitHub'da cluster
  erişim anahtarı tutulmaz.
- **dev (revizyon 2026-11-07):** Flux'ın image otomasyonu etiket değişikliğini
  git'e commit'leyerek çalışır; `main` kural setiyle korunduğu (ADR-0010) ve
  istisna tanınmadığı için bu yol kapalıdır. Bunun yerine CI, `main`'e giren
  her commit'ten sonra `deploy/` dizinini o commit'in image etiketleriyle
  **OCI artifact** olarak GHCR'a yayınlar (`tayfam-deploy:<sha>`) ve `dev`
  olarak etiketler. Ev cluster'ındaki Flux `OCIRepository` ile bu etiketi
  izler. CI yine cluster'a erişmez; yalnızca registry'ye yazar.
- **prod:** Yalnızca `vX.Y.Z` formatındaki git etiketleri dağıtılır; aynı
  artifact akışı `prod` etiketiyle kullanılır. Sürüm çıkarmak bilinçli bir
  adımdır. *Revizyon 2026-11-16 (ADR-0034):* bilinçli adım sürüm PR'ının
  (`dev` → `main`) birleştirilmesidir; etiketi CI atar ve prod iş akışını o
  etiket üzerinde `workflow_dispatch` ile başlatır.
- Migration'lar, her servisin pod'unda servis binary'sinin `migrate` alt
  komutunu çalıştıran bir init container ile uygulanır (ADR-0003). goose aynı
  anda yalnızca bir migration'ın çalışmasını kilitle garanti eder.
- Ev cluster'ında belleği korumak için Flux yalnızca `source-controller` ve
  `kustomize-controller` bileşenleriyle kurulur.

### Gizli bilgiler

- Gizli bilgiler **SOPS + age** ile şifrelenerek repoda tutulur; Flux
  cluster'da çözer.
- age özel anahtarı yalnızca cluster'da ve Murat'ın bilgisayarında bulunur.
  Her cluster'ın kendi anahtarı vardır.
- SOPS, ilk uygulama secret'ı olan identity'nin token imzalama anahtarıyla
  kuruldu (2026-11-07). Şifreli dosyalar `deploy/apps/<ortam>/secrets/*.sops.yaml`
  altındadır; yalnızca `data`/`stringData` değerleri şifrelenir. Flux bunları
  OCI artifact'ı uygularken cluster içinde çözer; CI hiçbir secret'ı açık
  haliyle görmez. Kurulum ve rotasyon: `docs/runbooks/sops.md`.
- Gizli değerler ekranda veya diskte açık halde bulunmadan üretilir ve
  doğrudan sops'a verilir (`scripts/new-signing-key.sh`).
- Cloudflare Tunnel token'ı şimdilik cluster'da elle oluşturulmuş secret
  olarak kalır (`docs/runbooks/ev-cluster-kurulumu.md`); token rotasyonu
  sırasında SOPS'a taşınır (ADR-0011 sertleştirme listesi, madde 13).

### Ortam ayrımı

Ortamlar hiçbir kaynağı paylaşmaz:

| Kaynak | dev | prod |
|--------|-----|------|
| Postgres cluster | ayrı | ayrı |
| R2 bucket'ları (dosyalar, yedekler) | ayrı | ayrı |
| Google / Apple OAuth client'ları | ayrı | ayrı |
| Firebase projesi (push) | ayrı | ayrı |
| Token imzalama anahtarları | ayrı | ayrı |
| Alan adı | `api-dev.tayfam.app` | `api.tayfam.app` |

### Ağ güvenliği

- Her namespace'te varsayılan olarak tüm trafik yasaktır (default deny).
  İzinler NetworkPolicy ile açıkça tanımlanır:
  - cloudflared → gateway
  - gateway → identity, core, chat
  - chat → core; outbox relay'leri için ADR-0002'deki yönler
  - servisler → kendi Postgres'leri
  - dış internet çıkışı yalnızca ihtiyacı olan servislere: identity (Google ve
    Apple anahtarları), chat (FCM), core (R2)
- Servisler arası mTLS şimdilik yoktur. İleride bir service mesh (örneğin
  Linkerd) ile ayrı bir öğrenme adımı olarak eklenebilir.

### Gözlemlenebilirlik

- Servisler **OpenTelemetry** ile metrik, log ve trace üretir. Trace bağlamı
  gRPC çağrıları boyunca taşınır; bir isteğin gateway'den veritabanına kadar
  yolu tek trace'te görülür.
- Cluster'da bir OpenTelemetry Collector verileri toplar.
- Varsayılan hedef cluster içindeki hafif bir Grafana stack'idir (Prometheus,
  Loki, Tempo, Grafana). Bellek yetmezse yalnızca Collector ayarı değiştirilerek
  Grafana Cloud'un ücretsiz katmanına geçilir.

### Yerel geliştirme

- Günlük geliştirme için Docker Compose kullanılır: Postgres ve dört servis.
  Hızlı geri bildirim döngüsü sağlar.
- Kubernetes'e özgü davranışlar dev cluster'ında denenir.

### 2. aşamaya geçiş (revizyon 2026-11-10)

- **Sunucu:** prod, Türkiye lokasyonlu, KVM tabanlı bir **VDS**'te çalışır
  (sağlayıcı: Komuta; aylık 500 TL altı; ≥ 4 GB, tercihen 8 GB bellek,
  2 vCPU, ≥ 40 GB SSD, Ubuntu 24.04 LTS). Bu ADR'deki "VPS" bu sunucudur.
  Kurulum ve sertleştirme: `docs/runbooks/vds-kurulumu.md`. Makinede içeri
  yalnızca SSH (yalnızca anahtarla, root ve parola girişi kapalı) açıktır;
  Kubernetes API'si (6443) internete açılmaz, kubectl SSH tüneliyle çalışır.
  `dev` evdeki WSL cluster'ında kalır.
- **Gerçek kullanıcı yok:** pilot öncesinde prod bir süre deneme alanı
  olarak kullanılır; kurallar (imzalı sürüm, ayrı anahtarlar, ortam ayrımı)
  yine prod kurallarıdır.
- **Yedekler pilot öncesi şarttır.** R2 henüz kurulu olmadığı için prod
  Postgres'i **yedeksiz** başlar; disk veya sunucu kaybında veri geri gelmez.
  Barman Cloud → R2 yedeği (ayrı bucket, yalnızca yedek yazabilen anahtar,
  ADR-0011 madde 11) ve en az bir geri yükleme denemesi ilk gerçek kullanıcı
  verisinden önce tamamlanır. Bu tamamlanmadan prod'a gerçek kullanıcı
  alınmaz.
- **Yönetim paneli prod'a aittir:** `admin.tayfam.app` rotası dev
  tunnel'ından prod tunnel'ına taşınır; mevcut Cloudflare Access uygulaması
  aynı adı korur. dev'de panel gerekirse ayrı ad ve ayrı Access uygulamasıyla
  açılır.
- **Gözlem:** VDS'te gözlem stack'i (Prometheus, Loki, Tempo, Grafana)
  yalnızca bellek yeterse cluster içinde çalışır; yetmezse ev cluster'ındaki
  gibi Grafana Cloud'un ücretsiz katmanı kullanılır (Collector ayarı).
- **Gizli bilgiler:** prod'un age anahtarı platform sahibinin bilgisayarında
  üretilip doğrudan cluster'a yüklenir; kalıcı kopyası yalnızca parola
  yöneticisindedir (dev anahtarının durduğu WSL'e konmaz). `.sops.yaml`'da
  her ortamın kendi kuralı ve alıcısı vardır; secret betikleri başka bir
  ortamın anahtarına şifrelenmiş dosyayı yazmaz. prod'un Cloudflare Tunnel
  token'ı baştan SOPS'tadır (`scripts/new-tunnel-token.sh`); dev'deki elle
  oluşturulmuş secret rotasyonda taşınır.
- **Sürüm:** `vX.Y.Z` etiketi yalnızca `main`'in birinci ebeveyn zincirindeki
  bir commit'i gösterebilir. prod iş akışı yeniden derlemez: o commit'in
  `main` CI'ında üretilip imzalanmış image'larını digest ile sabitler, prod
  artifact'ını imzalar ve `prod` olarak etiketler. VDS'teki Flux yalnızca
  prod iş akışının `refs/tags/v*` ile attığı imzayı kabul eder; dev artifact'ı
  (`main` imzası) prod'da, prod artifact'ı dev'de uygulanmaz.

### Yayına kadar VDS'in dev olarak kullanılması (revizyon 2026-11-12)

Platform sahibinin kararı (2026-11-11/12): ev bilgisayarı gün içinde kapalı
olduğu için VDS prod olarak kuruldu, yayına kadar dev olarak kullanılır;
yayından sonra ayrı bir dev kurulur. Bu süre için:

- **VDS main'i izler.** `deploy/clusters/vds` CI'ın main'de yayınladığı ve
  imzaladığı `dev` artifact'ını kullanır; `ci.yml` bu artifact'ta
  `apps/prod`'u da o commit'in image'larına sabitler. Etiketli sürüm gerekmez.
- **Cluster tanımları repodan uygulanır.** `apps/prod/flux-vds.yaml`'daki
  `vds-cluster` Kustomization'ı `deploy/clusters/vds`'i uygular; elle
  `kubectl apply` gerekmez.
- **Node üzerindeki işler adı konmuş Job'larla yapıldı (kapatıldı).** `deploy/hostops/vds`
  yalnızca `tayfam-hostops` namespace'inde (PSS `privileged`) çalışan,
  idempotent, ağsız Job'lar içerir; genel bir betik çalıştırma mekanizması
  yoktur. Gerekçe: sağlayıcıda konsol yok ve sunucu işleri için SSH bağımlılığı
  kaldırıldı. Kabul edilen risk: Flux zaten cluster-admin olduğundan repoya
  yazabilen sunucuda root olabiliyordu; bu düzen bunu yeni bir yetki olarak
  eklemez, ancak kullanımını kolaylaştırır. Telefon SSH anahtarı eklenince
  (aynı gün) `deploy/hostops` ve `vds-hostops` kaldırıldı; node üzerindeki
  işler yine SSH ile yapılır.
- **Secret'lar sunucuda üretildi** (CLAUDE.md kural 6'dan sapma): bunlar bu
  sunucunun kendi secret'ları; sunucu ele geçirilirse zaten erişilebilirler.
- Yayın öncesi bunların hepsi geri alınır ve bütün anahtarlar yenilenir
  (`docs/runbooks/vds-kurulumu.md`, "Pilot öncesi şartlar").
- Ubuntu 26.04'te `kernel.apparmor_restrict_unprivileged_unconfined=0`
  gerekir (Postgres süreçleri arası sinyaller AppArmor tarafından
  reddediliyordu); ayar node'da `/etc/sysctl.d/60-tayfam-apparmor.conf` ile
  kalıcıdır.

## Gerekçe

- Ev bilgisayarıyla başlamak, öğrenme aşamasında maliyeti sıfıra yakın tutar.
- k3s, Flux ve Tunnel birlikte, kurulumu makineden bağımsız hale getirir:
  taşıma, yeni bir node'u aynı repoya bağlamaktan ibarettir.
- dev'in 2. aşamada evde kalması, VPS'te yalnızca prod çalışmasını sağlar;
  daha küçük ve ucuz bir VPS yetebilir.
- Flux'ın repoyu kendisinin çekmesi (pull), CI'ın cluster'a erişim yetkisi
  taşımasından daha güvenlidir.

## Sonuçlar

- Ev cluster'ına WSL ayarıyla (`.wslconfig`) 4 vCPU ve 4 GB bellek ayrılır.
  Bu bellek k3s, Postgres, Flux, cloudflared ve dört servise yeter; gözlem
  stack'i sığmaz, bu yüzden ev cluster'ının metrik, log ve trace'leri Grafana
  Cloud'un ücretsiz katmanına gönderilir. VPS'te gözlem stack'i cluster içinde
  çalışabilir.
- WSL, Windows oturumu açıkken çalışır; bilgisayar kapalıyken veya oturum
  kapalıyken dev ortamı erişilemez.
- Elektrik veya internet kesintisinde dev ortamı erişilemez olur; bu kabul
  edilmiştir.
- Kurulum, yedekten geri yükleme ve VPS'e geçiş adımları `docs/runbooks/`
  altında belgelenir.
- Cloudflare tarafında iki tunnel, DNS kayıtları ve Access politikası
  tanımlanır.

## Değerlendirilen alternatifler

- **Hyper-V üzerinde ayrı bir VM:** Windows'tan daha bağımsız ve kendiliğinden
  açılabilir, ama Windows Pro gerektirir ve daha fazla kaynak ister; WSL
  yeterli bulundu.
- **Hemen VPS kiralamak:** Daha güvenilir, ama gerçek kullanıcı yokken gereksiz
  maliyet.
- **Tek cluster'da dev ve prod (VPS'te):** Tek makine yönetilir, ama daha fazla
  bellek gerektirir ve dev'deki bir hata prod'u etkileyebilir.
- **Docker Compose ile dağıtım:** Daha basit, ama ADR-0001'deki öğrenme
  hedefini karşılamaz.
- **CI'dan `kubectl apply` ile dağıtım (push):** Kurulumu kolay, ama GitHub'da
  cluster yetkisi tutmayı gerektirir.
- **Postgres'i cluster dışında, doğrudan VM'de çalıştırmak:** İşletmesi basit,
  ama operatör tabanlı veritabanı yönetimi ve R2'ye yedekleme deneyimini
  kaybettirir.
- **Workers VPC:** Worker'ların özel ağdaki servislere erişmesini sağlar;
  gateway Worker'da çalışmadığı için bu mimaride karşılığı yoktur.
