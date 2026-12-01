# F3 · Execution DAG ve kritik yol analizi

**Takvim** · 6–8. haftalar · 36–45 kişi-gün

**Girdi** · F2 span, invocation ve kalite tabloları. **Teslim** · Her uygun trace için sürümlü DAG, gözlenen süre, yeniden kurulan süre, kritik yol ve calling context tree.

## Derleme ve süre hesabı

1. Yanıtı temsil eden kökün başlangıç/bitişini sabitle. Ebeveyn, spawn, bekleme ve join kanıtlarını çıkar. Bir servisin aynı trace’te ikinci çağrılması yeni invocation oluşturur.
2. Parent’ı child başlangıç/bitiş olaylarında böl. Harcanan zamanı yerel iş, RPC istek/yanıt, DB işlemi ve açıklanabilen bekleme segmentlerine ata. İç içe süreyi parent ve child’a iki kez yazma. Başlangıç, bitiş, spawn ve join olayları sıfır ağırlıklıdır.
3. Sıralı işin ardılına, paralel işin kendi dalına kenar ekle. Join yalnız beklenen dallara bağlanır. Erken başlayan dalın zaman farkını gözlenen başlatma bağımlılığıyla koru. Yanıttan sonra süren detached işi katalogda tut, yanıt yolundan ayır.
4. CLIENT/SERVER zamanları tutarsızsa aynı süreçteki süreyi koru ve sınır ihlalini raporla. Saat farkı güvenle çözülemiyorsa dışla. Zaman örtüşmesinden tek başına join veya eşzamanlılık garantisi çıkarma. Join beklemesini hem dalda hem parent’ta sayma. Açıklanamayan boşluğu keyfî bekleme ekleyerek kapatma.
5. Topolojik sıralamada her düğüm için bitiş = düğüm süresi + öncül bitişlerinin maksimumu. Yanıt bitişinden en geç biten öncülü geri izle. Eşitlikte kararlı ID sırası seç ve eşit kritik dalları işaretle. Sıralanmış olaylardan oluşan DAG’da replay O(V+E); olayların ön sıralaması O(S log S), S span sayısıdır.
6. Seçilen kritik yolun çakışmayan segmentlerini servis, operasyon ve çağıran bağlamında topla. Mutlak yeniden kurma hatasını gözlenen kök süresiyle karşılaştır. Baseline uyumu tek başına doğru nedenselliği kanıtlamaz.

## Kabul ve kanıt

- [ ] Sıralı, eşzamanlı, gecikmeli spawn, iç içe, eşit kritik yol ve detached fixture’larında beklenen kenarlar, süreler ve yanıt yolları birebir eşleşir. Kritik katkılar toplamı baseline süresini verir.
- [ ] Döngü, eksik kök, çözülemeyen join veya zaman anomalisi olan trace neden koduyla simülasyon dışına alınır. Dışlanmış trace global gözlem sayaçlarında kalır.
- [ ] Önerilen pilot kapısı her seçili endpoint’te trace’lerin en az %90’ının uygun olmasıdır. Uygunluk için mutlak süre hatası ≤ max(1 ms, gözlenen sürenin %1’i) ve nedensellik kontrolleri gerekir. Dışlama öncesi hata dağılımı ayrıca yayımlanır.
- [ ] CRISP ile ortak semantik taşıyan referans örneklerinde kritik servis ve operasyon sırası karşılaştırılır. Eşit yol, bekleme sahipliği veya model farkı için açıklama kaydedilir. Pilot sahibi örnek bir seri DB ve bir fan-out trace’ini waterfall üzerinde elle doğrular.

[Genel bakış ve mimari](00-genel-bakis-ve-mimari.md) · [Sonraki faz: F4](F4-gecikme-simulasyonu.md)
