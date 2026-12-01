# F1 · Tempo’dan tarihsel trace alımı

**Takvim** · 2–3. haftalar · 23–30 kişi-gün

**Girdi** · F0 bağlantı profili ve pilot listesi. **Teslim** · Tekrar başlatılabilir ingestion worker, değişmez snapshot ve kapsama raporu.

## Keşif, getirme ve yayınlama

1. Kaynak, tenant, UTC yarı açık zaman aralığı ve TraceQL filtresini dondur. Üyeliği kök başlangıcına göre tam trace üzerinde doğrula. DB yoğun kohort için güncel ve eski DB attribute adlarını birlikte tara. Genel trafik için ayrıca filtresiz veya giriş bazlı taban örneklemi al.
2. `GET /api/search` ile zaman penceresi başına aday kimlikleri keşfet. Limit dolduğunda pencereyi ikiye böl. En küçük aralıkta doygunluk sürerse kapsama açığını işaretle. Arama ilk bulunan N sonucu döndürebilir. Pencere bölme tek başına temsiliyet garantisi vermez. [Tempo HTTP API](https://grafana.com/docs/tempo/latest/api_docs/)
3. Tenant + trace ID ile tekilleştir. Sınırlı kuyruktan `GET /api/v2/traces/{traceID}` ile tüm trace’i getir. Dar keşif penceresini getirme çağrısına taşımak sınırı aşan span’leri kaybettirebilir. Yanıt biçimini F0’da doğrulanmış decoder ile çöz.
4. Başlangıç ayarı olarak 5 dakika, arama limiti 1.000, 4 keşif ve 16 getirme worker’ı, en çok 50 getirme isteği/s, 30 s timeout ve en çok 3 yeniden deneme kullan. F0’daki servis bütçesi daha düşükse onu uygula. 429 için Retry-After, geçici hatalarda jitter’lı geri çekilme, kalıcı yetki hatasında işi durdurma uygula.
5. Seçilen ID’leri ve bölüm durumunu kalıcılaştır. Geçici parçaları checksum ile doğrula, manifesti son adımda atomik yayımla. Yarım kalan iş aynı ID listesinden devam eder.

## Ne kadar veri?

| Hedef | Endpoint başına başlangıç aralığı |
|---|---:|
| Bağımlılık keşfi / ilk tahmin | 100–500 / 500–1.000 |
| P50 / P95 | 1.000–2.000 / 2.000–5.000 |
| P99 / keşif amaçlı P99.9 | 10.000–30.000 / 100.000+ |

PoC için 1–2 günde 100–500 bin, ilk migration için 7 günde 1–5 milyon, kapsamlı analiz için 14–30 günde 5–30 milyon trace planla. Trafik döngüsü, sampling politikası ve güven aralığı süreyi belirler. 50 trace/s kesintisiz hızda 5 milyon trace yaklaşık 27,8 saat, 30 milyon yaklaşık 6,9 gün sürer. Retention’ın kalan süresi bu bütçeyi karşılamalıdır. Disk tahmini için trace sayısı × ortalama span sayısı × ölçülen sıkıştırılmış bayt/span değerine DAG, indeks, sonuç ve geçici alan eklenir.

**Katmanlı seçim.** Kök servis, normalize endpoint ve zaman dilimi üzerinden kota uygula. Tam trace’ten sonra DB çağrı sayısını 0, 1–5, 6–10, 11–25, 26–50, 51–100, 101–250 ve 251+ gruplarına ayır. Yol imzası, hata, gecikme, DB hedefi ve sürüm dağılımlarını kontrol et. Fazla örneklenen nadir grupların aday ve seçilen sayısını sakla. Güvenilir trafik sayaçlarıyla kalibre edilemeyen seçimde sonuç kapsamı gözlenen örnekle sınırlıdır.

## Kabul ve kanıt

- [ ] Kontrollü kaynakta bilinen tüm uygun ID’ler bir kez yayımlanır. Sınırı aşan trace tam kalır. Minimum pencere doygunluğu ve retention kaynaklı kayıp raporda görünür.
- [ ] 429, timeout, 403 ve worker kesintisi testlerinde istek tavanı korunur. Yeniden başlatma sonrası aynı sabit aday listesi aynı üyelik ve içerik checksum’larını üretir.
- [ ] Her adayın son durumu alınan, örnekleme dışı, kapsam dışı veya hata olarak açıklanır. Yayımlanmamış parçalar okuyucuya görünmez. Tenant kimlik bilgisi loglarda bulunmaz.
- [ ] PoC koşumunda trace/s, bayt/span, tekrar denemeler, doygun pencere sayısı ve Tempo sorgu gecikmesi başlangıç ölçümüyle raporlanır. Bütçe aşımında worker yükü düşürülür.

[Genel bakış ve mimari](00-genel-bakis-ve-mimari.md) · [Sonraki faz: F2](F2-normalizasyon-ve-katalog.md)
