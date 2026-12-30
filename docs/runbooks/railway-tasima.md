# prod'u Railway'e taşıma

Karar: [ADR-0054](../adr/0054-railway-tek-container.md). VDS ile Railway'de tünel
**aynı anda açık olamaz**: istekler iki veritabanına dağılır.

## Railway ayarları

Proje `tayfam`, bölge `europe-west4`, kaynak bu repo, dal `main` ("Wait for CI" açık).

| Servis | Dockerfile | Diğer |
|---|---|---|
| `postgres` | `deploy/railway/postgres/Dockerfile` | birim: `/var/lib/postgresql/veri` |
| `tek` | `deploy/railway/Dockerfile` | sağlık yolu `/`, süre 180 sn, `PORT=8000`, 1 kopya, alan adı yok |
| `yedek` | `deploy/railway/Dockerfile.yedek` | cron `0 23 * * *` (UTC), yeniden başlatma yok; **geçişten sonra kurulur** |

Gizli değerler ortak değişken olarak yazılır, servislere başvuruyla verilir:

- `postgres`: altı `*_DB_*_PASSWORD`; `POSTGRES_PASSWORD` ayrıca üretilir.
- `tek`: altı parola, `DB_HOST`, R2 bilgisi ve uygulama anahtarları.
  `TUNNEL_TOKEN` geçişe kadar verilmez (`TUNNEL_TOKEN_BEKLEYEN` olarak durur).
- `yedek`: üç `*_DB_OWNER_PASSWORD`, `DB_HOST` ve R2 bilgisi.

## Taşıma

VDS'te bir kez:

```sh
curl -fsSLo railway-tasima.sh https://raw.githubusercontent.com/murattarslan-dev/Tayfam-Api/main/scripts/railway-tasima.sh && chmod +x railway-tasima.sh
```

1. Railway'de proje ayarlarından proje token'ı oluştur; VDS'te
   `./railway-tasima.sh gizliler`. Sonra token'ı sil.
2. Prova: `postgres` ve `tek` tünelsiz, boş veritabanıyla açılır; loglara bakılır.
3. Aydınlatma Metni'nin yeni sürümü yayımlanır.
4. Geçiş (~10 dk kesinti): Railway'de `tek` durdurulur, `postgres`'e geçici TCP proxy
   açılır. VDS'te `./railway-tasima.sh eski-durdur`, ardından
   `./railway-tasima.sh veri HOST PORT`.
5. TCP proxy kapatılır, `TUNNEL_TOKEN` verilir, `tek` açılır. Uygulama denenir.
6. `yedek` kurulur ve bir kez elle çalıştırılır.
7. VDS'te `./railway-tasima.sh temizle` (geçici DB parolaları).

## Geri dönüş

Railway'de `tek` durdurulur, VDS'te `./railway-tasima.sh eski-ac`. Geçişten sonra
Railway'e yazılan veri VDS'e dönmez.
