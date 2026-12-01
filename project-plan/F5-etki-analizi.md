# F5 · Etki analizi ve senaryo karşılaştırması

**Takvim** · 11–12. haftalar · 24–30 kişi-gün

**Girdi** · F4 eşlenmiş baseline/senaryo sonuçları, F1 katmanları ve trafik sayaçları. **Teslim** · Genel etki, servis/endpoint/DB sıralaması ve karşılaştırılabilir iki senaryo raporu.

## Hesap ve yorum

1. Aynı uygun trace ve aynı ağırlıkla baseline B, tahmin S ve bireysel fark D=S−B dizilerini oluştur. Genel ek süre = ΣwD/Σw. Yüzde değişim = 100 × (ağırlıklı ortalama S / ağırlıklı ortalama B − 1). Sıfır paydada yüzdeyi tanımsız göster.
2. Her dağılım için değerleri sırala. Kümülatif ağırlığın q × toplam ağırlığa ilk ulaştığı değer Qq’dur. P50/P90/P95/P99 sun. **Q95(S)−Q95(B)** endpoint P95 değişimidir. **Q95(D)** istek bazında artışın P95’idir. İki metriği ayrı adlandır. Endpoint yüzdeliklerini ortalayarak genel yüzdelik üretme.
3. Temsili katmanda trafik hacmi N ve seçilen n biliniyorsa her kayda N/n ağırlık ver. Seçim veya uygunluk yanlılığını ayrıca raporla. Bilinmeyen tail sampling altında yalnız gözlenen kohort sonucunu göster. Kapsamı eksik kohortu tüm trafiğe genişletme.
4. En çok etkilenen giriş servislerini ve endpoint’leri yanıt P95 değişimine göre sırala. İç servis için o servise gelen invocation’ın yeniden hesaplanan giriş–bitiş süresini karşılaştır. DB için çağrı sayısı, eşleşen işlem ve kritik yolda görülme oranını göster. Ayrı bir görünümde toplam ağırlıklı kök artışına göre giriş endpoint’lerini sırala. İç içe servis etkileri toplanamaz.
5. Senaryo A/B için aynı dataset, motor, kohort, ağırlık ve percentile yöntemi gerekir. Drill-down’da en fazla değişen örnek trace, önceki/yeni kritik yol ve kullanılan kural görünür.

## Örneklem yeterliliği ve kabul

- [ ] Eşit ağırlıklı iki trace için (B,S)=(10,60),(100,100) ms ise P95 değişimi 0 ms, P95(D) 50 ms ve ortalama artış 25 ms çıkar. Seyrek bir katmanı on kat fazla örnekleyen ikinci fixture’da ağırlıklı sonuç bilinen popülasyon dağılımını verir.
- [ ] Endpoint ve zaman dilimi bazında aday, seçilen, uygun ve dışlanan sayılarını, ağırlık kaynağını ve etkili örnek büyüklüğünü raporla. Takvim bloklarını yeniden örnekleyen eşlenmiş bootstrap ile %95 güven aralığı üret. Yetersiz bağımsız blok varsa belirsizliği ölçülemedi olarak işaretle.
- [ ] Önerilen toplama durdurma kuralı iki ardışık bağımsız pencere eklemesinde hedef yüzdeliğin değişiminin ≤ max(1 ms, %5) ve güven aralığı yarı genişliğinin ≤ max(2 ms, tahmini mutlak etkinin %10’u) olmasıdır. Trafik döngüsü temsil edilmeli, DB sayısı ve yeni yol imzaları da incelenmelidir. Desteklenmeyen P99 için sayı bastırılır ve eksik kohort belirtilir.
- [ ] F4 ile toplam uygun trace ve eşleşme sayısı tutarlıdır. A/B sırasında kohort değişirse karşılaştırma durur. Sıralamadaki her satır örnek trace ve ağırlık kaynağına geri izlenebilir.

[Genel bakış ve mimari](00-genel-bakis-ve-mimari.md) · [Sonraki faz: F6](F6-topoloji-ve-gorsellestirme.md)
