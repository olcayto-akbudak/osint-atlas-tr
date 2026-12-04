"""index.html + navcore.js + nav.js statik denetimi.
Kullanım: python -I web/check_html.py <proje_klasoru> <node.exe> <cikti_klasoru>
- Tüm betikleri tek dosyada birleştirip `node --check` (aynı global kapsamda yinelenen let/const yakalanır)
- $('id') ile kullanılan her id DOM'da var mı; yinelenen id var mı
- Kaldırılan modüller (AIS, yağış radarı, OONI, kablolar, sesli) arayüze geri gelmiş mi
"""
import re, sys, subprocess, pathlib
root, node, out = pathlib.Path(sys.argv[1]), sys.argv[2], pathlib.Path(sys.argv[3])
html = (root / "index.html").read_text(encoding="utf-8")
inline = re.findall(r"<script>(.*?)</script>", html, re.S)
navcore = (root / "web" / "navcore.js").read_text(encoding="utf-8")
nav = (root / "web" / "nav.js").read_text(encoding="utf-8").replace("'use strict';", "", 1)
oc = (root / "web" / "osintcore.js").read_text(encoding="utf-8").replace("if(typeof module!=='undefined')module.exports=OsintCore;", "")
os_ = (root / "web" / "osint.js").read_text(encoding="utf-8").replace("'use strict';", "", 1)
nav = nav + "\n;\n" + os_
combined = "\n;\n".join(inline + [navcore.replace("if(typeof module!=='undefined')module.exports=NavCore;", ""), oc, nav])
out.mkdir(parents=True, exist_ok=True)
f = out / "combined.js"
f.write_text("'use strict';\n" + combined, encoding="utf-8")
r = subprocess.run([node, "--check", str(f)], capture_output=True, text=True)
print("node --check (birleşik betik):", "OK" if r.returncode == 0 else "HATA\n" + r.stderr[:2000])
# aynı kapsamda yinelenen üst düzey let/const/function adları
decl = re.findall(r"(?:^|[;\n])\s*(?:let|const)\s+([A-Za-z_$][\w$]*)", combined)
names = []
for m in re.finditer(r"(?:^|[;\n}])\s*(let|const)\s+([^;=]+?)=", combined):
    pass
ids = re.findall(r'\sid="([^"]+)"', html)
dups = sorted({i for i in ids if ids.count(i) > 1})
used = set(re.findall(r"\$\('([A-Za-z0-9_]+)'\)", combined))
dyn = {"routeShow", "atlasToast"}  # çalışma anında eklenen
missing = sorted(u for u in used if u not in ids and u not in dyn)
print("yinelenen id:", dups or "yok")
print("$('id') DOM'da olmayan:", missing or "yok")
lower = html.lower() + nav.lower()
banned = {"AIS/denizcilik": r"\bais\b|denizcilik paneli|vessel", "yağış radarı": r"rainviewer|yağış radar", "OONI": r"ooni", "denizaltı kablo": r"denizaltı kablo|/api/cables", "sesli yönlendirme": r"speechsynthesis|speechrecognition"}
for k, pat in banned.items():
    print(f"kaldırılan modül '{k}':", "YOK (doğru)" if not re.search(pat, lower) else "BULUNDU!")
sys.exit(1 if r.returncode or dups or missing else 0)
