# Kurulum, derleme ve test (Windows 11 x64)

Gerekenler: Go 1.22+ (bu oturumda 1.27.4 ile denendi). İnternet: harita karoları, OSRM, Nominatim, Overpass, TomTom için gerekir.

## Test
```powershell
go vet .
go test .                                   # 76 birim testi, ağ gerektirmez
go test -tags integration -run Live -v .    # canlı Gaziantep→Kilis / Kilis→Kadirli regresyonu (internet)
node web\navcore.test.js                    # NavCore (gerçek OSRM yanıtı ile)
node web\osintcore.test.js                  # OsintCore (23 test)
python -I web\check_html.py . node.exe %TEMP%\atlascheck
```

## Tek EXE derleme (yalnız istendiğinde)
```powershell
$env:GOOS="windows"; $env:GOARCH="amd64"; $env:CGO_ENABLED="0"
go build -trimpath -ldflags "-s -w" -o OSINT-Atlas-TR-v6.5-dev.exe .
Get-FileHash .\OSINT-Atlas-TR-v6.5-dev.exe -Algorithm SHA256
```
`index.html` ve `web/*.js` (navcore, nav, osintcore, osint) EXE içine gömülür; ek dosya gerekmez. Kullanıcı verileri `%AppData%\OSINT-Atlas-TR\` içinde kalır (v5 dosya adları korunur; TomTom DPAPI dosyası yeniden girilmeden kullanılır).

## Çalıştırma
- EXE'yi çift tıkla → varsayılan tarayıcıda `http://127.0.0.1:<rastgele port>` açılır.
- Sabit port: `OSINT-Atlas-TR-v6.5-dev.exe -port 18765`. Tarayıcı açmadan: `set ATLAS_NO_BROWSER=1`. Taşınabilir/test veri klasörü: `set ATLAS_DATA_DIR=D:\AtlasVeri` (verilmezse `%AppData%\OSINT-Atlas-TR`).
- Konum için tarayıcıdan izin ver ve Windows Ayarlar › Gizlilik ve güvenlik › Konum açık olmalı.

## Smart App Control / SmartScreen
İmzasız EXE engellenebilir. Güvenlik korumalarını kapatmanız gerekmez/önerilmez. Seçenekler: kaynaktan kendiniz derlemek, ya da kod imzalama sertifikası ile imzalamak. Bu paket gerçek Windows'ta EXE olarak uçtan uca test **edilmemiştir**.

## Kaynak bütünlüğü
Kaynak dosyalarının SHA256 değerleri `SHA256SUMS.txt` içindedir.
