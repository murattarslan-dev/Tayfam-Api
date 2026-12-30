# ADR-0054: prod Railway'de, tek container

- **Durum:** Önerildi
- **Tarih:** 2026-12-30
- **Karar veren:** Murat Arslan (2026-12-30 sohbeti: "4 servis tek container
  ile Railway'e geçelim, Kubernetes, Flux vs. gerekmez orada")
- **Yerini aldığı:** [ADR-0053](0053-prod-oracle-always-free.md)
- **Değiştirdiği:** [ADR-0006](0006-dagitim-ve-ortamlar.md) (prod'un VPS, k3s ve
  Flux ile dağıtımı; gizli değerlerin SOPS ile tutulması)

## Bağlam

Ücretli VDS 2027-01-11'de yenileniyor; gelir ve etkin kullanıcı yok denecek
kadar az. Oracle hesabı açılamadı. Railway kullanım kadar ücret alıyor ve platform
sahibinin aboneliği var. Dört ayrı servis dört ayrı bellek ve ağ maliyeti demek.

## Karar

1. gateway, identity, core, chat ve cloudflared tek image'da çalışır. `cmd/tek`
   önce migration'ları uygular, sonra her birini **ayrı kullanıcıyla** başlatır;
   biri çıkarsa container'ın tamamı kapanır ve Railway yeniden başlatır.
2. Servis kodu, gRPC sınırları ve veritabanı sahipliği değişmez. Servisler
   loopback'ten konuşur. Kubernetes'in servis token'larını `cmd/tek` üretir:
   anahtar yalnızca bellektedir, token'lar 10 dakikalıktır, doğrulama aynıdır
   (ADR-0013).
3. Postgres 18 ayrı serviste, kendi image'ımızla ve kalıcı birimle çalışır. Üç
   veritabanı ve owner/app rolleri korunur; ağdan yalnızca bu roller, yalnızca
   kendi veritabanına ve TLS ile girer; superuser ağdan giremez.
4. Dış trafik yine Cloudflare Tunnel'dan girer; Railway'de alan adı açılmaz.
5. Gece yedeği (ADR-0052) Railway cron servisi olur: 02:00, aynı R2 ve age anahtarı.
6. Ayarlar `deploy/railway/prod.env`'dedir. Gizli değerler Railway
   değişkenlerindedir; her servise yalnızca gerekenler verilir.
7. Railway `main`'i izler ve CI yeşil olunca derler. VDS kapanana kadar Flux
   manifestleri kalır; sonra ayrı PR ile silinir.

## Seçenekler

- **Dört ayrı Railway servisi:** yalıtım daha iyi, bellek ve ağ maliyeti fazla.
- **Tek süreçte birleştirme:** daha az bellek, ama servis sınırlarını bozar.
- **Workers/Supabase:** backend'in yeniden yazılması gerekir.

## Riskler

- **Kişisel veri yurt dışına çıkar** (Railway, Hollanda; şirket ABD'de). Geçişten
  önce Aydınlatma Metni güncellenir. KVKK md. 9 için standart sözleşme
  yapılmaması platform sahibinin bilerek aldığı risktir.
- Dağıtımda ve bir servis çöktüğünde birkaç saniye ile bir dakika kesinti olur.
- Maliyet kullanıma bağlıdır; Railway'de harcama sınırı ayrıca konur.

## Ele geçirilirse

- **Bir servis:** ayrı kullanıcıda çalıştığı için diğerlerinin ortam değişkenlerini,
  token'larını ve belleğini okuyamaz. Pod sınırı ve NetworkPolicy yoktur: çekirdek
  açığı bulan saldırgan dördüne birden ulaşır, dışarıya bağlantı da kısıtlanmaz.
- **`cmd/tek`:** root çalışır ve tüm gizli değerleri görür; ağdan yalnızca
  sabit cevaplı sağlık ucu açıktır. Bu, k3s'teki kubelet'in yerini tutan yeni bir
  tek noktadır.
- **Railway hesabı:** bütün gizli değerlere ve veritabanına ulaşır. Hesapta 2FA
  açık olmalıdır. Yedekler age ile şifreli olduğundan Railway'den açılamaz.
