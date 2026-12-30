# ADR-0053: prod'un Oracle Always Free (ARM) sunucusuna taşınması

- **Durum:** Yerini [ADR-0054](0054-railway-tek-container.md) aldı (2026-12-30:
  Oracle hesabı açılamadı). Çok mimarili image'lar kaldı, taşıma betiği silindi.
- **Tarih:** 2026-12-30
- **Karar veren:** Murat Arslan (2026-12-30 sohbeti: barındırma maliyeti 0 TL)
- **Değiştirdiği:** [ADR-0006](0006-dagitim-ve-ortamlar.md) "İki aşamalı
  barındırma": prod'un Türkiye'de bir VPS'te çalışması

## Bağlam

Uygulamanın geliri ve etkin kullanıcısı yok denecek kadar az; ücretli VDS
2027-01-11'de yenileniyor. Oracle'ın ücretsiz katmanı 2 OCPU / 12 GB ARM
sunucu veriyor. Workers/Supabase backend'in yeniden yazılmasını gerektirir.

## Karar

1. prod, Oracle Frankfurt'ta tek node'lu k3s'e taşınır: `VM.Standard.A1.Flex`,
   2 OCPU, 4 GB. Aynı manifestler, secret'lar, tünel ve age anahtarı kullanılır.
2. Image'lar `linux/amd64` ve `linux/arm64` için derlenir (Go çapraz derleme).
3. Taşıma `scripts/oracle.sh` ile yapılır: önce tüneli ve gece yedeği kapalı
   prova kurulumu, sonra kısa kesintiyle döküm, geri yükleme ve geçiş.
4. Oracle imajında `ufw` kullanılmaz (sunucunun açılmasını engelleyebilir);
   imajın iptables kuralları korunur, yalnızca k3s için gereken değiştirilir.
5. 2027-01-05'e kadar çalışmazsa taşıma bırakılır, proje dondurulur.

## Riskler

- **Kişisel veri yurt dışına çıkar** (veritabanı Almanya'da). Geçişten önce
  Aydınlatma Metni güncellenir. KVKK md. 9 için standart sözleşme yapılmaması
  platform sahibinin bilerek aldığı risktir.
- **Sunucu geri alınabilir.** Boşta sayılma ölçütü CPU, ağ ve bellek
  kullanımının üçünün de 7 gün %20'nin altında kalmasıdır; 4 GB'ta bellek bunun
  üstünde kalır. Bu yüzden 12 GB'ın tamamı alınmaz.
- Ücretsiz hak değişebilir. Dönüş: gece yedeği (ADR-0052) ve bu betik.

## Ele geçirilirse

Hasar sınırı VDS ile aynıdır. Ek olarak pod'ların Oracle metadata servisine ve
açılış diskine (iSCSI) erişimi node'da kapatılır.
