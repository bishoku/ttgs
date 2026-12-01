# TTGS çalışma standardı

- Birim nanosaniye, aralık UTC [başlangıç, bitiş). API sunumu ayrıca ms kullanabilir.
- Mock Tempo ve motor için aynı deterministik fixture kullanılır. Yeni nedensellik kuralları için sayısal golden örnek eklenir.
- Faz tamamlanırken Go testlerini, ilgili kabul kontrollerini ve varsa frontend build'i çalıştır. Sonucu ve açık kapıları reports altında kaydet, sonra commit oluştur.
- SQL, bind değerleri ve kaynak token'ları analitik veriye veya loglara yazılmaz. Tenant deployment tarafından sabitlenir.
- Web frontend için bu aşamada test dosyası eklenmez.
