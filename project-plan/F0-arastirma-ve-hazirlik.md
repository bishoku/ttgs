# F0 · Araştırma, mimari ve trace hazırlığı

**Takvim** · 1. hafta · 8–12 kişi-gün

**Girdi** · Salt okunur Tempo erişimi, örnek iş akışları, servis ve DB sahipleri. **Teslim** · Hazırlık raporu, referans koşumları, mimari karar kayıtları ve test veri seti.

## Çalışma paketi

| İş | Üretilecek kanıt |
|---|---|
| F0-01 / F0-02 | CRISP ve LatenSeer’in yürütme varsayımlarını, girdi şemalarını, sürümlerini ve yeniden kullanım koşullarını karşılaştır. |
| F0-03 | CRISP referans örneğini ve LatenSeer’den en az bir what-if örneğini çalıştır. Girdi, komut, sürüm ve çıktıyı sakla. |
| F0-04 | Tempo kimlik doğrulaması, tenant başlığı, retention, arama limitleri, trace getirme biçimi ve izin verilen istek hızını işletim ekibiyle ölç. |
| F0-05 | En az 10.000 benzersiz trace üzerinde kök varlığı, orphan, negatif süre, RPC eşleşmesi, DB kimliği ve zaman kaymasını endpoint bazında say. |
| F0-06 / F0-07 | Kimlik, zaman birimi, gözlenen ve çıkarılan bağımlılık, dışlama nedeni, veri saklama ve tenant izolasyonu kararlarını kaydet. |
| F0-08 | Sıralı, paralel, iç içe, detached ve eksik trace’ler için elle çizilmiş DAG, beklenen kritik yol ve RTT sonuçları hazırla. |

## Pilot seçimi ve kabul

- [ ] 10–20 servise dokunan pilotta en az bir DB yoğun giriş, bir paralel fan-out ve bir kontrol endpoint’i bulunur. Her biri için trace sahibi, örnek kimlik ve doğrulanabilir response sınırı kaydedilir.
- [ ] İki araştırma örneğinin sonuçları tekrarlanabilir. Referans ortamı kurulamıyorsa ilgili araştırma kriteri açık kalır ve sapma kararı kayda girer.
- [ ] 10.000 trace hazırlık taraması için asgari hedeftir. Raporda sorgu aralığı, keşfedilen/getirilen trace sayıları ve oranların paydaları vardır. P99 için yeterlilik ayrıca F1 ve F5’te değerlendirilir.
- [ ] Pilot sahibi hangi client span’inin bir DB operasyonunu temsil ettiğini ve async yanıt sınırını örneklerle onaylar. Kimliği belirsiz DB’ler ve join’i çözülemeyen akışlar için kapsam kaybı listelenir.
- [ ] F3 kalite toleransı, F5 örnek durdurma kuralı, F6 donanımı, F7 deney bütçesi ve Tempo yük tavanı yazılıdır. Pilotun hiçbir kritik akışı güvenilir biçimde izlenemiyorsa instrumentation eksikleri giderilip aynı tarama tekrarlanır.

[Genel bakış ve mimari](00-genel-bakis-ve-mimari.md) · [Sonraki faz: F1](F1-tempo-ingestion.md)
