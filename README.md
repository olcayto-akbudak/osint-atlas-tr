# OSINT Atlas TR

**Türkiye odaklı, açık kaynak istihbarat (OSINT) ve coğrafi durum farkındalığı masaüstü uygulaması.**
Uçuşlar, uydular, depremler ve afetler, haberler, nüfus, haberleşme yapıları, rota ve güzergâh güvenliği
tek haritada; yerel yapay zekâ ile özetlenir. Tek bir Windows EXE olarak çalışır, kurulum gerektirmez.

Sürüm **6.5-dev** · Go 1.22+ · Gömülü web arayüzü · Lisans: AGPL-3.0

---

## İçindekiler
- [Ne yapar?](#ne-yapar)
- [Modüller](#modüller)
- [Veri kaynakları](#veri-kaynakları)
- [Hızlı başlangıç](#hızlı-başlangıç)
- [Kaynaktan derleme](#kaynaktan-derleme)
- [Ayarlar](#ayarlar)
- [Mimari](#mimari)
- [Güvenlik ve gizlilik](#güvenlik-ve-gizlilik)
- [Testler](#testler)
- [Sorumlu kullanım](#sorumlu-kullanım)
- [Bilinen sınırlar](#bilinen-sınırlar)
- [Lisans](#lisans)

---

## Ne yapar?

OSINT Atlas TR, kamuya açık veri kaynaklarını **tek bir harita üzerinde** birleştirir ve her bilginin
kaynağını, zamanını ve doğruluk sınırını açıkça gösterir. Hedef kitle; afet ve kriz takibi yapanlar,
gazeteciler, araştırmacılar, coğrafya/uzaktan algılama öğrencileri ve haritayla çalışan meraklılardır.

Temel ilkeler:
- **Kaynak gösterilir, uydurulmaz.** Yapay zekâ yalnızca uygulamanın topladığı kanıtı özetler; kanıtla
  uyuşmayan cevaplar reddedilir.
- **Yerel çalışır.** Sunucu yalnızca `127.0.0.1` üzerinde açılır; kayıtlar ve anahtarlar bilgisayarda kalır.
- **Kişi takibi yapmaz.** Uygulama yerler, olaylar ve altyapı ile ilgilenir; kişisel profil çıkarmaz
  (ör. OSM değişikliklerinde düzenleyen kullanıcı adı döndürülmez).

## Modüller

| Modül | Ne yapar |
|---|---|
| 🔍 Yer arama | Nominatim ile arama; şehir/ilçe **merkezini** idari alan ortasından ayırt eder ("⚠ MERKEZ DEĞİL" etiketi) |
| 🧭 Koordinat girişi | Ondalık, DMS, UTM ve **MGRS** (`37SCA 59900-55885`); 1 m–10 km hassasiyet, dönüşüm doğruluğu < 1,5 m |
| 🚗 Rota ve navigasyon | OSRM rota + alternatifler, ara durak, manevra adımları, rota dışı uyarı, kalan süre/mesafe |
| 🛣️ Güzergâh güvenliği | Rota boyunca OSM hız sınırı, EDS/hız kamerası, ortalama hız koridoru; parçalı sorgu, iptal, yeniden deneme |
| 🚦 Canlı trafik | TomTom akış karoları, olaylar, canlı varış süresi (anahtar yalnız yerel sunucuda) |
| ✈️ Uçuşlar | ADS-B kaynaklı canlı uçak konumları, askerî uçak filtresi |
| 🛰️ Uydular | CelesTrak TLE (2 saat kuralı, disk önbelleği), SatNOGS + TLE API yedeği; Türk uyduları ve yer gözlem grupları; görüntüleme uydusu geçiş tahmini |
| 🌍 Deprem ve afet | AFAD, Kandilli, USGS, GDACS, NASA EONET; saatler tek zaman diliminde tutarlı |
| 🔥 Yangın | NASA FIRMS aktif yangın noktaları |
| 📰 Haberler | GDELT ve RSS kaynaklarından konuma bağlı haberler |
| 👥 Nüfus | WorldPop: daire/halka nüfusu, **haberleşme yapısı çevresi nüfus** (jeodezik halkalar + en yakın kule bölgesi/Voronoi) |
| 📡 Haberleşme yapıları | OSM haberleşme kuleleri (görünen alan / şehir taraması), OpenCellID içe aktarma ve sorgu |
| 🗺️ Tarihsel görüntü | Esri Wayback uydu görüntüsü arşivi, Wayback Machine sayfa arşivi |
| 🔎 OSINT araçları | GPS ızgarası, güneş konumu/gölge, fotoğraf EXIF okuma, görüş alanı, CSV/KML dışa aktarma |
| 📁 Vaka dosyası | Gözlem kaydı, kanıt dosyası (SHA-256 özetiyle), arşiv bağlantısı |
| 🤖 Yapay zekâ | Yerel Ollama modeli ile soru yönlendirme ve katman özetleri; kanıtsız cevap reddi |
| 🏔️ 3D arazi | MapLibre ile 3D arazi görünümü (havalimanı, uçak, uydu katmanları) |

Ayrıntılı sürüm geçmişi: [DEGISIKLIKLER.md](DEGISIKLIKLER.md)

## Veri kaynakları

Tüm kaynaklar kamuya açıktır. Her biri kendi kullanım şartlarına tabidir; uygulama hız sınırlarına uyar
(ör. Nominatim en çok 1 istek/sn) ve sonuçları önbelleğe alır.

| Alan | Kaynak |
|---|---|
| Harita, yer arama, yol/altyapı | OpenStreetMap, Nominatim, Overpass API |
| Rota | OSRM (router.project-osrm.org) |
| Trafik | TomTom Traffic API (kendi anahtarınız gerekir) |
| Deprem | AFAD, Kandilli Rasathanesi (KOERI), USGS |
| Afet | GDACS, NASA EONET |
| Yangın | NASA FIRMS |
| Uydu | CelesTrak, SatNOGS, TLE API |
| Uçuş | ADS-B açık veri kaynakları (adsb.fi, adsbdb) |
| Nüfus | WorldPop API |
| Haberleşme yapıları | OSM, OpenCellID (kendi dosyanızı içe aktarırsınız) |
| Haber | GDELT, RSS |
| Görüntü arşivi | Esri World Imagery Wayback, Internet Archive |
| Hava | Open-Meteo |

## Hızlı başlangıç

### Hazır EXE ile
1. [Releases](../../releases) sayfasından (yayımlandığında) `OSINT-Atlas-TR-v6.5-dev.exe` dosyasını indirin
   ya da [kaynaktan derleyin](#kaynaktan-derleme).
2. Çift tıklayın. Varsayılan tarayıcıda `http://127.0.0.1:<port>` açılır.
3. Konum özelliği için tarayıcıya izin verin ve Windows **Ayarlar › Gizlilik ve güvenlik › Konum** açık olsun.

İmzasız EXE'ler Windows SmartScreen / Akıllı Uygulama Denetimi tarafından engellenebilir. Güvenlik
korumalarını kapatmanız önerilmez; bunun yerine kaynaktan kendiniz derleyin.

### Komut satırı seçenekleri

```powershell
.\OSINT-Atlas-TR-v6.5-dev.exe -port 18765     # sabit port
```

| Ortam değişkeni | Açıklama |
|---|---|
| `ATLAS_NO_BROWSER=1` | Tarayıcıyı otomatik açma |
| `ATLAS_DATA_DIR=D:\AtlasVeri` | Veri klasörü (varsayılan `%AppData%\OSINT-Atlas-TR`) — taşınabilir kullanım için |

## Kaynaktan derleme

Gerekenler: [Go 1.22+](https://go.dev/dl/) (1.27.4 ile test edildi). Node.js ve Python yalnızca JS/HTML
testleri için gerekir.

```powershell
git clone https://github.com/olcayto-akbudak/osint-atlas-tr.git
cd osint-atlas-tr
go build -o atlas.exe .
.\atlas.exe
```

Dağıtım için küçük, tek dosyalık Windows EXE:

```powershell
$env:GOOS="windows"; $env:GOARCH="amd64"; $env:CGO_ENABLED="0"
go build -trimpath -ldflags "-s -w" -o OSINT-Atlas-TR-v6.5-dev.exe .
Get-FileHash .\OSINT-Atlas-TR-v6.5-dev.exe -Algorithm SHA256
```

`index.html` ve `web/*.js` EXE içine gömülür; ek dosya gerekmez. Ayrıntı: [KURULUM_VE_DERLEME.md](KURULUM_VE_DERLEME.md)

## Ayarlar

| Ayar | Nerede | Not |
|---|---|---|
| TomTom API anahtarı | Uygulama içi ayar kartı | Windows'ta **DPAPI** ile şifrelenip yerelde saklanır; tarayıcıya hiç gönderilmez |
| Overpass sunucuları | "Overpass ayarları" kartı | Sıra, önbellek süresi, sunucu testi; yalnız `https` adresleri kabul edilir |
| Yerel yapay zekâ | [Ollama](https://ollama.com) kurulu olmalı | Model adı uygulama içinden seçilir; Ollama yoksa diğer modüller çalışmaya devam eder |
| OpenCellID | Dosya içe aktarma | Kendi indirdiğiniz CSV dosyası yerel dizine alınır |

Kullanıcı verileri (ayarlar, önbellek, vaka dosyaları, günlükler) `%AppData%\OSINT-Atlas-TR\` altındadır.

## Mimari

```
Tarayıcı (index.html + web/*.js, EXE'ye gömülü)
        │  yalnız 127.0.0.1, Host/Origin/Sec-Fetch denetimi
        ▼
Go yerel sunucu (main.go)
  ├─ geocode.go        yer arama + merkez sınıflandırma
  ├─ routing.go        OSRM rota, doğrulama, güzergâh güvenliği
  ├─ overpass*.go      ortak Overpass istemcisi: failover, geri çekilme, hız sınırı, disk önbelleği
  ├─ osint.go          AFAD/Kandilli, FIRMS, Wayback, GDELT, GDACS, askerî uçak, nüfus, OSM değişiklikleri
  ├─ sats.go           TLE önbelleği, yedek kaynaklar, Türk uyduları
  ├─ celltowers.go     OSM haberleşme yapıları, OpenCellID dizini
  ├─ towerpop.go       kule çevresi nüfus (WorldPop halkalar + Voronoi)
  ├─ tomtom.go         trafik vekili (anahtar sunucuda)
  ├─ ai.go, ai_more.go yapay zekâ yönlendirici ve özetler (Ollama)
  ├─ cases.go          vaka dosyası, kanıt SHA-256, DPAPI anahtar deposu
  ├─ stability.go      tek örnek, günlük, önbellek temizliği, panik koruması, /api/diag
  └─ security.go       yerel sunucu koruması
```

| Dosya | İçerik |
|---|---|
| `web/osintcore.js` | DOM'dan bağımsız OSINT hesapları (GPS ızgarası, güneş, EXIF, görüş alanı, UTM/MGRS, geçiş, CSV/KML) |
| `web/osint.js` | OSINT araç kartları ve vaka dosyası arayüzü |
| `web/navcore.js` | DOM'dan bağımsız navigasyon geometrisi |
| `web/nav.js` | Navigasyon, rota, güvenlik, TomTom ve yapay zekâ arayüz bağlamaları |
| `secure_windows.go` / `secure_other.go` | DPAPI ile anahtar şifreleme (Windows) |

## Güvenlik ve gizlilik

- Sunucu yalnızca **localhost**'ta dinler; `Host`, `Origin`, `Sec-Fetch-Site` ve JSON içerik türü
  denetlenir. Kötü niyetli bir web sitesi DNS rebinding / CSRF ile yerel API'leri kullanamaz.
- API anahtarları **istemciden kabul edilmez**; yalnız yerelde DPAPI ile şifreli saklanır.
- Kullanıcı tarafından girilen sunucu adresleri (Overpass, Wayback) SSRF'e karşı doğrulanır.
- Telemetri yoktur; uygulama yalnızca seçtiğiniz katmanların veri kaynaklarına bağlanır.

## Testler

```powershell
go vet .
go test .                                   # 76 birim testi, ağ gerektirmez
go test -tags integration -run Live -v .    # canlı rota regresyonu (internet gerekir)
node web\navcore.test.js                    # 12 test
node web\osintcore.test.js                  # 23 test
python -I web\check_html.py . node.exe $env:TEMP\atlascheck
```

## Sorumlu kullanım

Bu araç kamuya açık verileri birleştirir; yeni bir veri toplamaz. Yine de:
- Kişileri izlemek, taciz etmek veya kişisel profil çıkarmak için **kullanmayın**.
- Askerî/kritik altyapıya ilişkin bilgileri yerel mevzuata uygun kullanın.
- Veri kaynaklarının kullanım şartlarına ve hız sınırlarına uyun.
- Afet bilgilerinde resmî kurumların (AFAD vb.) duyurularını esas alın.

## Bilinen sınırlar

- Genel Overpass sunucuları yoğun saatlerde zaman aşımına düşebilir; uygulama önbellek ve yedek sunucu
  kullanır ama sonuç gelmeyebilir.
- Konum eşleme seçili rota çizgisine izdüşümdür; tam yol ağı eşlemesi (map matching) değildir.
- 3D görünümde yalnız havalimanı, uçak ve uydu katmanları gösterilir.
- WorldPop nüfusu modellenmiş yerleşik nüfustur; anlık kalabalık veya abone sayısı değildir.
- EXE imzasızdır; SmartScreen uyarısı verebilir.

## Lisans

Telif © 2026 olcayto-akbudak

[GNU Affero Genel Kamu Lisansı v3.0 (AGPL-3.0)](LICENSE). Kodu kullanabilir, değiştirebilir ve
dağıtabilirsiniz; değiştirilmiş bir sürümü dağıtırsanız veya ağ üzerinden hizmet olarak sunarsanız
kaynak kodunu aynı lisansla açmanız gerekir. Veri kaynakları bu lisansın kapsamında değildir.
