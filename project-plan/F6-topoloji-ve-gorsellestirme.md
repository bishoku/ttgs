# F6 · Topoloji ve trace görselleştirmesi

**Takvim** · 13–14. haftalar · 24–30 kişi-gün

**Girdi** · F2 düğüm/kenar indeksleri, F3 DAG ve F5 sonuçları. **Teslim** · Kurumsal topolojiden tek isteğin kritik yoluna inen üç görünüm.

## Gezinme ve veri erişimi

| Düzey | Kullanıcı işlemi | Uygulama |
|---|---|---|
| Kurumsal | Hangi domain veya DB kümesinde etki yoğun? | Domain/namespace veya Louvain topluluğuna göre kümeler. Çağrı, gecikme ve etki filtreleri. |
| Servis | Seçili servisi kim çağırıyor, hangi DB’ye gidiyor? | Yönlü bir adımlık komşuluğu sunucudan getir. Sonraki adımı kullanıcı açar. Kenarda adet, hedef ve kapsam göster. |
| Trace | Bu isteğin yanıtını hangi dal geciktirdi? | Waterfall ile ELK.js DAG’ı aynı invocation ID üzerinden bağla. Baseline/senaryo kritik yolunu ve slack’i göster. |

Graphology grafiğini React bileşen ağacının dışında tut. Sigma.js/WebGL ile çiz. ForceAtlas2 yerleşimini Web Worker’da hesapla, dataset ve topoloji sürümüne göre önbelleğe al. Zoom ile etiket ve kenar ayrıntısını artır. Düğüm koordinatları senaryo değişince korunur. Filtre sonucunda gizlenen kenar sayısını, okun uç yönünü ve renk ölçeğinin birimini göster.

## Kabul benchmark’ı

Referans ortamı 16 GB RAM, donanım hızlandırmalı Chromium ve 1080p viewport’tur. CPU, GPU, tarayıcı sürümü ve ağ profili rapora girer. En az 2.000 servis/DB düğümü ve 50.000 yönlü toplu kenar içeren, yoğun hub’ları olan fixture kullanılır. Görünür düğüm/kenar sayısı her ölçüme eklenir.

| Ölçüm | Geçiş eşiği |
|---|---:|
| Önbellekli topolojinin gezinilebilir hale gelmesi | ≤3 s |
| Senaryolu pan/zoom sırasında kare hızı | ≥45 FPS |
| Seçimden detay paneli güncellemesine P95 | ≤150 ms |
| Komşuluk sorgusu P95 | ≤500 ms |
| Önbellekli grafik API P95 | ≤1 s |
| Soğuk ilk yerleşim, arka planda | ≤30 s |
| Tarayıcı sekmesinin tepe bellek kullanımı | ≤750 MB |

- [ ] Sürüm öncesi aynı fixture ile 5 soğuk/sıcak açılış, en az 100 seçim ve 100 komşuluk sorgusu kaydedilir. Belgelenen varsayılan görünüm ve yoğun servis görünümünde ayrı ayrı 30 s pan/zoom oynatılır. 1 saniyelik FPS ölçümlerinin alt %5’lik değeri eşikle karşılaştırılır.
- [ ] Kullanıcı bir kümeyi açıp kritik DB’ye ulaşır, bağlı endpoint’i seçer ve tek trace’te kuralın etkisini okuyabilir. Sayılar rapor API’siyle eşleşir. Senaryo değişiminde sabit düğümlerin koordinatları aynı kalır.
- [ ] API ve tarayıcı ölçümleri ayrı raporlanır. Soğuk yerleşim sırasında filtre ve seçim kullanılabilir. En yoğun düğüm sorgusunda uygulanan kenar limiti ve kalan sonuç sayısı görünür.

[Genel bakış ve mimari](00-genel-bakis-ve-mimari.md) · [Sonraki faz: F7](F7-dogrulama-ve-surum.md)
