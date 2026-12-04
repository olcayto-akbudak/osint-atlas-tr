// OSINT Atlas TR v6.1 — OSINT araçları arayüzü. Hesaplamalar OsintCore'da (test edilir); burası DOM/harita bağlamalarıdır.
'use strict';
const OC=OsintCore;
const OL={};for(const k of ['gps','mil','eq','fire','gdacs','gdelt','acled','osm','sun','view','meas','pass','popc','cases','cells'])OL[k]=map?L.layerGroup().addTo(map):null;
const fmtTR=iso=>{const d=new Date(iso);return isNaN(d)?'—':d.toLocaleString('tr-TR',{timeZone:'Europe/Istanbul'})+' TSİ'};
const nTR=(v,d=1)=>Number(v).toLocaleString('tr-TR',{maximumFractionDigits:d});
async function apiJSON(path,opt){const r=await fetch(path,opt);const t=await r.text();if(!r.ok){let m=t;try{const j=JSON.parse(t);m=j.error||t}catch{}throw Error(m.trim().slice(0,260)||('HTTP '+r.status))}return JSON.parse(t)}
const postJSON=(path,body)=>apiJSON(path,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});
function viewBounds(){const b=map.getBounds();return {south:b.getSouth(),west:b.getWest(),north:b.getNorth(),east:b.getEast()}}
const bq=b=>`south=${b.south.toFixed(4)}&west=${b.west.toFixed(4)}&north=${b.north.toFixed(4)}&east=${b.east.toFixed(4)}`;
function ensure2D(){if(mapMode==='3d')chooseMode('physical')}

// ---------- Harita araç modu (ölçüm, nokta seçme) ----------
let toolHandler=null;
window.atlasTool=ll=>{if(!toolHandler)return false;toolHandler(ll);return true};
function pickPoint(statusId,msg,cb){ensure2D();state(statusId,'🖱 '+msg+' (iptal: Esc)');map.getContainer().style.cursor='crosshair';toolHandler=ll=>{toolHandler=null;map.getContainer().style.cursor='';cb([ll.lat,ll.lng])}}
document.addEventListener('keydown',e=>{if(e.key==='Escape'&&toolHandler){toolHandler=null;map.getContainer().style.cursor='';finishMeasure(true)}});
function placeOrPick(statusId,msg,cb){if(selectedPlace&&Number.isFinite(selectedPlace.lat)&&$('useSelected').checked)cb([selectedPlace.lat,selectedPlace.lon]);else pickPoint(statusId,msg,cb)}

// ---------- Vakaya ekleme kayıt defteri (açılır pencerelerden) ----------
const caseRefs=[];
function caseBtn(item){caseRefs.push(item);return `<br><button class="mini" onclick="caseAddRef(${caseRefs.length-1})">📁 Vakaya ekle</button>`}
window.caseAddRef=i=>{const it=caseRefs[i];if(it)caseAdd(Object.assign({type:'place'},it))};

// ---------- 1–2) Uçuş anomalileri: GPS karıştırma, acil kodlar, askerî ----------
let acSamples=[];
window.addEventListener('atlas:aircraft',ev=>{const now=Date.now();for(const a of ev.detail||[])acSamples.push(Object.assign({_t:now},a));acSamples=acSamples.filter(a=>now-a._t<30*60e3).slice(-20000);drawGpsGrid();drawSquawks(ev.detail||[]);if($('milOn').checked)loadMil()});
function drawGpsGrid(){OL.gps.clearLayers();if(!$('gpsJamOn').checked){state('gpsJamStatus','Kapalı.');return}
 const cells=OC.gpsGrid(acSamples,Number($('gpsCell').value));let hi=0,mid=0;
 for(const c of cells){if(c.level==='yetersiz')continue;const col=c.level==='yüksek'?'#ff4d4d':c.level==='orta'?'#ffc44c':'#37d18c';if(c.level==='yüksek')hi++;if(c.level==='orta')mid++;
  L.rectangle([[c.s,c.w],[c.n,c.e]],{color:col,weight:1,fillColor:col,fillOpacity:c.level==='düşük'?.08:.3}).bindPopup(`<b>GPS doğruluk göstergesi</b><br>Uçak: ${c.total} · düşük doğruluk bildiren: ${c.bad} (%${nTR(c.ratio*100,0)})<br>Seviye: ${c.level}<br><small>ADS-B NACp&lt;8 / NIC&lt;7 / GPS kaybı bildirimi. Karıştırma, aldatma (spoofing) veya uçak arızası olabilir; kesin kanıt değildir.</small>`+caseBtn({title:`GPS doğruluk ${c.level} (${c.bad}/${c.total})`,lat:(c.s+c.n)/2,lon:(c.w+c.e)/2,source:'ADS-B (adsb.fi) NIC/NACp',note:'Son 30 dk örneklem'})).addTo(OL.gps)}
 const n=new Set(acSamples.map(a=>a.hex)).size;
 state('gpsJamStatus',`Son 30 dk: ${n} uçak · ${cells.filter(c=>c.level!=='yetersiz').length} hücre · yüksek ${hi}, orta ${mid}. Yalnız ADS-B v2 uçakları ölçülür; hücrede <3 uçak varsa gösterilmez.`,hi>0)}
$('gpsJamOn').onchange=drawGpsGrid;$('gpsCell').onchange=drawGpsGrid;
function drawSquawks(list){const al=OC.squawkAlerts(list);const box=$('squawkList');box.replaceChildren();
 if(!al.length){box.textContent='Şu an haritadaki uçaklarda acil durum kodu yok.';return}
 for(const a of al){const d=document.createElement('button');d.className='alertRow';d.textContent=`🚨 ${a.flight||a.hex} · ${a.labels.join(' · ')} · irtifa ${a.alt??'—'} ft`;d.onclick=()=>{ensure2D();if(Number.isFinite(a.lat))map.setView([a.lat,a.lon],9)};box.append(d)}
 state('alertInfo',`🚨 ${al.length} uçakta acil durum kodu: ${al.map(a=>(a.flight||a.hex)+' '+a.squawk).join(', ')} · Kaynak: ADS-B`,true)}
let milBusy=false;
async function loadMil(){if(milBusy)return;milBusy=true;try{const c=map.getCenter();const j=await apiJSON(`/api/mil-aircraft?lat=${c.lat.toFixed(3)}&lon=${c.lng.toFixed(3)}&dist=300`);OL.mil.clearLayers();
 for(const a of j.ac){L.circleMarker([a.lat,a.lon],{radius:7,color:'#0b1e32',fillColor:'#ff7b2e',weight:2,fillOpacity:.95}).bindTooltip('Askerî işaretli: '+esc(String(a.flight||a.r||a.hex).trim())).bindPopup(`<b>Askerî işaretli uçak</b><br>${esc(String(a.flight||'').trim()||'—')} · ${esc(a.r||'')} · ${esc(a.t||'')} ${esc(a.desc||'')}<br>İrtifa ${esc(a.alt_baro)} ft · hız ${esc(a.gs)} kt · squawk ${esc(a.squawk)}<br><small>${esc(j.notice)}</small>`+caseBtn({title:'Askerî işaretli uçak '+String(a.flight||a.hex).trim(),lat:a.lat,lon:a.lon,source:j.source,note:`${a.r||''} ${a.t||''} · alınma ${j.fetched}`})).addTo(OL.mil)}
 state('milStatus',`${j.ac.length} askerî işaretli uçak (merkezin 300 deniz mili çevresi) · ${fmtTR(j.fetched)} · ${j.source}`)}catch(e){state('milStatus','Askerî liste alınamadı: '+e.message,true)}finally{milBusy=false}}
$('milOn').onchange=()=>{if($('milOn').checked)loadMil();else{OL.mil.clearLayers();state('milStatus','Kapalı.')}};

// ---------- 3) Türkiye depremleri (AFAD / Kandilli) ----------
async function loadEq(){state('eqStatus','Sorgulanıyor…');try{const j=await apiJSON(`/api/eq-tr?source=${$('eqSrc').value}&hours=${$('eqHours').value}&minmag=${$('eqMin').value}`);OL.eq.clearLayers();
 for(const q of j.quakes){const col=q.mag>=5?'#ff3030':q.mag>=4?'#ff8a3d':q.mag>=3?'#ffc44c':'#9fd3ff';
  L.circleMarker([q.lat,q.lon],{radius:Math.max(3,q.mag*2.2),color:'#0b1e32',weight:1,fillColor:col,fillOpacity:.85}).bindTooltip(`M${nTR(q.mag)} · ${esc(q.place)}`).bindPopup(`<b>M${nTR(q.mag)} ${esc(q.magType)}</b> · ${esc(q.place)}<br>${fmtTR(q.time)} · derinlik ${nTR(q.depthKm)} km${q.quality?' · '+esc(q.quality):''}<br>Kaynak: <a target="_blank" rel="noopener" href="${goodURL(j.sourceUrl)}">${esc(j.source)}</a>`+caseBtn({title:`Deprem M${q.mag} ${q.place}`,lat:q.lat,lon:q.lon,url:j.sourceUrl,source:j.source,note:`${q.time} UTC · derinlik ${q.depthKm} km`})).addTo(OL.eq)}
 const mx=j.quakes.reduce((m,q)=>Math.max(m,q.mag),0);state('eqStatus',`${j.quakes.length} deprem · en büyük M${nTR(mx)} · ${j.source} · alınma ${fmtTR(j.fetched)}. ${j.notice}`)}catch(e){state('eqStatus','Deprem verisi alınamadı: '+e.message,true)}}
$('eqLoad').onclick=loadEq;$('eqClear').onclick=()=>{OL.eq.clearLayers();state('eqStatus','Temizlendi.')};

// ---------- 4) NASA FIRMS ----------
async function keyStatus(){try{const j=await apiJSON('/api/keys?name=firms');state('firmsKeyStatus',j.saved?'FIRMS anahtarı DPAPI ile kayıtlı.':'FIRMS anahtarı yok. firms.modaps.eosdis.nasa.gov/api/map_key adresinden ücretsiz alınır.')}catch(e){state('firmsKeyStatus','Anahtar durumu okunamadı',true)}}
$('firmsKeySave').onclick=async()=>{try{await postJSON('/api/keys?name=firms',{key:$('firmsKey').value.trim()});$('firmsKey').value='';keyStatus()}catch(e){state('firmsKeyStatus','Kaydedilemedi: '+e.message,true)}};
$('firmsKeyDel').onclick=async()=>{if(!confirm('Kayıtlı NASA FIRMS anahtarı silinsin mi?'))return;try{await apiJSON('/api/keys?name=firms',{method:'DELETE'});keyStatus()}catch(e){state('firmsKeyStatus','Silinemedi',true)}};
$('firmsLoad').onclick=async()=>{ensure2D();const b=viewBounds();state('firmsStatus','Görünen alan sorgulanıyor…');try{const j=await apiJSON(`/api/firms?${bq(b)}&sensor=${$('firmsSensor').value}&days=${$('firmsDays').value}`);OL.fire.clearLayers();
 for(const f of j.fires)L.circleMarker([f.lat,f.lon],{radius:Math.min(12,4+Math.sqrt(f.frp||0)),color:'#3a0a00',weight:1,fillColor:f.daynight==='N'?'#ff2d55':'#ff8c00',fillOpacity:.9}).bindPopup(`<b>🔥 Isıl anomali</b> · ${esc(f.sensor)}<br>${fmtTR(f.time)} · güven ${esc(f.confidence||'—')} · FRP ${nTR(f.frp)} MW · ${f.daynight==='N'?'gece':'gündüz'}<br><small>${esc(j.notice)}</small>`+caseBtn({title:'FIRMS ısıl anomali',lat:f.lat,lon:f.lon,source:'NASA FIRMS '+f.sensor,note:`${f.time} · FRP ${f.frp} MW · güven ${f.confidence}`})).addTo(OL.fire);
 state('firmsStatus',`${j.fires.length} tespit · ${j.sensor} · son ${j.days} gün · alınma ${fmtTR(j.fetched)}. ${j.notice}`)}catch(e){state('firmsStatus',e.message,true)}};
$('firmsClear').onclick=()=>{OL.fire.clearLayers();state('firmsStatus','Temizlendi.')};

// ---------- 12) GDACS ----------
$('gdacsLoad').onclick=async()=>{state('gdacsStatus','Sorgulanıyor…');try{const j=await apiJSON('/api/gdacs?days='+$('gdacsDays').value);OL.gdacs.clearLayers();const col={Red:'#ff3030',Orange:'#ff9a2e',Green:'#37d18c'};
 for(const g of j.events)L.marker([g.lat,g.lon],{icon:L.divIcon({className:'',iconSize:[22,22],iconAnchor:[11,11],html:`<div class="gdacsIcon" style="background:${col[g.alert]||'#888'}">${esc(g.type)}</div>`})}).bindPopup(`<b>${esc(g.typeTR||g.type)} · ${esc(g.alertTR||g.alert)} uyarı</b><br>${esc(g.name)}${g.country?' · '+esc(g.country):''}<br>${esc(g.severity||'')}<br>${esc(g.from)} → ${esc(g.to)}<br><a target="_blank" rel="noopener" href="${goodURL(g.report)}">GDACS raporu</a><br><small>${esc(j.notice)}</small>`+caseBtn({title:`GDACS ${g.typeTR} ${g.alertTR}: ${g.name}`,lat:g.lat,lon:g.lon,url:g.report,source:j.source})).addTo(OL.gdacs);
 state('gdacsStatus',`${j.events.length} olay (son ${j.days} gün) · kırmızı ${j.events.filter(x=>x.alert==='Red').length}, turuncu ${j.events.filter(x=>x.alert==='Orange').length} · ${fmtTR(j.fetched)}`)}catch(e){state('gdacsStatus','GDACS alınamadı: '+e.message,true)}};
$('gdacsClear').onclick=()=>{OL.gdacs.clearLayers();state('gdacsStatus','Temizlendi.')};

// ---------- 11) GDELT olayları ----------
$('gdeltLoad').onclick=async()=>{ensure2D();const b=viewBounds();state('gdeltStatus','GDELT olay dosyaları indiriliyor (her biri ~1 MB)…');try{const j=await apiJSON(`/api/gdelt-events?${bq(b)}&files=${$('gdeltFiles').value}`);OL.gdelt.clearLayers();
 const f=$('gdeltFilter').value,keep=e=>f==='all'||(f==='conflict'?Number(e.rootCode)>=14:f==='coop'?Number(e.rootCode)<=8:true);const list=j.events.filter(keep);
 for(const e of list){const conflict=Number(e.rootCode)>=14;L.circleMarker([e.lat,e.lon],{radius:Math.min(10,3+Math.log2(1+e.mentions)),color:'#0b1e32',weight:1,fillColor:conflict?'#ff5c8a':'#6bb8ff',fillOpacity:.8}).bindPopup(`<b>${esc(e.category||e.rootCode)}</b> · ${esc(e.place)}<br>Aktörler: ${esc(e.actor1||'—')} → ${esc(e.actor2||'—')}<br>Bahsedilme ${e.mentions} · kaynak ${e.sources} · ton ${nTR(e.tone)} · Goldstein ${nTR(e.goldstein)}<br>Eklendi: ${fmtTR(e.added)}${e.geoType<=2?'<br><span class="warn">Konum ülke/il düzeyinde (yaklaşık)</span>':''}<br><a target="_blank" rel="noopener noreferrer" href="${goodURL(e.url)}">Kaynak haber</a><br><small>${esc(j.notice)}</small>`+caseBtn({title:`GDELT: ${e.category} · ${e.place}`,lat:e.lat,lon:e.lon,url:e.url,source:'GDELT 2.0',note:`Eklendi ${e.added} · bahsedilme ${e.mentions}`})).addTo(OL.gdelt)}
 state('gdeltStatus',`${list.length} olay (${j.events.length} içinden filtre) · dosyalar: ${j.files.join(', ')}${j.failedFiles?' · alınamayan: '+j.failedFiles:''}. ${j.notice}`)}catch(e){state('gdeltStatus','GDELT alınamadı: '+e.message,true)}};
$('gdeltClear').onclick=()=>{OL.gdelt.clearLayers();state('gdeltStatus','Temizlendi.')};

// ---------- 13) ACLED CSV içe aktarma ----------
$('acledFile').onchange=async e=>{const f=e.target.files[0];if(!f)return;if(f.size>30e6){state('acledStatus','Dosya 30 MB\'tan büyük',true);return}
 const r=OC.acledEvents(await f.text());if(!r.ok){state('acledStatus',r.error,true);return}OL.acled.clearLayers();
 for(const ev of r.events.slice(0,5000))L.circleMarker([ev.lat,ev.lon],{radius:Math.min(12,4+Math.sqrt(ev.fatalities)),color:'#0b1e32',weight:1,fillColor:ev.fatalities?'#c0392b':'#e67e22',fillOpacity:.85}).bindPopup(`<b>${esc(ev.type)}</b> · ${esc(ev.subType)}<br>${esc(ev.date)} · ${esc(ev.location)}, ${esc(ev.admin1)} ${esc(ev.country)}<br>${esc(ev.actor1)}${ev.actor2?' / '+esc(ev.actor2):''} · ölü: ${ev.fatalities}<br><small>${esc(ev.notes).slice(0,500)}</small><br>Kaynak: ${esc(ev.source)} · konum hassasiyeti ${esc(ev.precision||'—')}`+caseBtn({title:`ACLED ${ev.type}: ${ev.location}`,lat:ev.lat,lon:ev.lon,source:'ACLED '+(ev.source||''),note:`${ev.date} · ${ev.subType} · ${ev.id}`})).addTo(OL.acled);
 state('acledStatus',`${r.events.length} ACLED olayı yüklendi${r.events.length>5000?' (ilk 5000 gösteriliyor)':''}. Veri yalnız bu oturumda, tarayıcıda tutulur; ACLED lisans koşulları geçerlidir.`);if(r.events.length){ensure2D();map.fitBounds(OL.acled.getLayers().map(l=>l.getLatLng()).reduce((b,p)=>b.extend(p),L.latLngBounds([])))}};
$('acledClear').onclick=()=>{OL.acled.clearLayers();$('acledFile').value='';state('acledStatus','Temizlendi.')};

// ---------- 14) OSM değişiklikleri ----------
$('osmLoad').onclick=async()=>{ensure2D();const b=viewBounds();if(b.north-b.south>0.06||b.east-b.west>0.06){state('osmStatus','Alan çok geniş: ~5 km genişliğe kadar yakınlaştır (zoom 14+).',true);return}
 state('osmStatus','Overpass sorgulanıyor (sunucular yoğunsa uzun sürebilir)…');try{const j=await apiJSON(`/api/osm-changes?${bq(b)}&days=${$('osmDays').value}`);OL.osm.clearLayers();
 for(const c of j.changes)L.circleMarker([c.lat,c.lon],{radius:6,color:'#0b1e32',weight:1,fillColor:c.isNew?'#00e0b0':'#b48cff',fillOpacity:.9}).bindPopup(`<b>${esc(c.kind)}${c.isNew?' · OSM\'ye yeni eklendi':' · değiştirildi (sürüm '+c.version+')'}</b><br>${esc(c.name||c.detail)}<br>Haritalama: ${fmtTR(c.timestamp)}<br><a target="_blank" rel="noopener" href="${goodURL(c.url)}">OSM geçmişi</a>`+caseBtn({title:`OSM ${c.kind} ${c.isNew?'yeni':'değişen'}: ${c.name||c.detail}`,lat:c.lat,lon:c.lon,url:c.url,source:'OpenStreetMap'})).addTo(OL.osm);
 state('osmStatus',`${j.changes.length} değişiklik (yeni: ${j.changes.filter(c=>c.isNew).length}) · ${j.since.slice(0,10)} sonrası · ${j.cached?'önbellek':'sunucu'} ${j.server} · ${fmtTR(j.fetched)}${j.stale?' · ⚠ ESKİ önbellek':''}. ${j.notice}`)}catch(e){state('osmStatus','OSM değişiklikleri alınamadı: '+e.message,true)}};
$('osmClear').onclick=()=>{OL.osm.clearLayers();state('osmStatus','Temizlendi.')};

// ---------- 5) Esri Wayback ----------
let wbReleases=[],wbLeft=null,wbRight=null;const wbLine=document.createElement('div');wbLine.className='wbLine';
async function wbInit(){try{const j=await apiJSON('/api/wayback/releases');wbReleases=j.releases;for(const id of ['wbRelease','wbRelease2']){const s=$(id);s.replaceChildren();for(const r of wbReleases)s.add(new Option(r.date+' sürümü',String(r.id)))}
 if(wbReleases.length>12)$('wbRelease2').selectedIndex=12;state('wbStatus',`${wbReleases.length} Esri Wayback sürümü (en yeni ${wbReleases[0]?.date}). ${j.notice}`)}catch(e){state('wbStatus','Wayback listesi alınamadı: '+e.message,true)}}
const wbRel=id=>wbReleases.find(r=>String(r.id)===String($(id).value));
function wbLayer(r){return L.tileLayer(r.tileUrl,{maxZoom:19,maxNativeZoom:19,attribution:'Esri World Imagery Wayback '+r.date})}
function wbRemove(){for(const l of [wbLeft,wbRight])if(l)map.removeLayer(l);wbLeft=wbRight=null;wbLine.remove();map.off('move zoom',wbClip)}
function wbClip(){if(!wbLeft||!wbRight)return;const nw=map.containerPointToLayerPoint([0,0]),se=map.containerPointToLayerPoint(map.getSize()),r=Number($('wbSwipe').value)/100,x=nw.x+(se.x-nw.x)*r;
 wbLeft.getContainer().style.clip=`rect(${nw.y}px,${x}px,${se.y}px,${nw.x}px)`;wbRight.getContainer().style.clip=`rect(${nw.y}px,${se.x}px,${se.y}px,${x}px)`;wbLine.style.left=(r*100)+'%'}
$('wbShow').onclick=()=>{ensure2D();const r=wbRel('wbRelease');if(!r)return;wbRemove();wbLeft=wbLayer(r).addTo(map);wbLeft.bringToFront();state('wbStatus',`Gösterilen: Esri Wayback ${r.date} sürümü. Çekim tarihi için “Noktanın çekim tarihi”.`)};
$('wbCompare').onclick=()=>{ensure2D();const a=wbRel('wbRelease'),b=wbRel('wbRelease2');if(!a||!b)return;wbRemove();wbLeft=wbLayer(a).addTo(map);wbRight=wbLayer(b).addTo(map);map.getContainer().append(wbLine);map.on('move zoom',wbClip);setTimeout(wbClip,50);
 state('wbStatus',`Karşılaştırma: sol ${a.date} · sağ ${b.date}. Kaydırıcıyla ayır. Aynı görüntü iki sürümde de olabilir; çekim tarihini her iki taraf için sorgula.`)};
$('wbSwipe').oninput=wbClip;$('wbOff').onclick=()=>{wbRemove();state('wbStatus','Wayback katmanı kapatıldı.')};
$('wbMeta').onclick=()=>placeOrPick('wbStatus','Çekim tarihi sorgulanacak noktaya tıkla',async p=>{state('wbStatus',`📅 ${p[0].toFixed(5)}, ${p[1].toFixed(5)} için çekim tarihi sorgulanıyor (Esri metadata, birkaç saniye)…`);const out=[];for(const id of wbRight?['wbRelease','wbRelease2']:['wbRelease']){const r=wbRel(id);try{const j=await apiJSON(`/api/wayback/meta?release=${r.id}&lat=${p[0].toFixed(6)}&lon=${p[1].toFixed(6)}`);
  out.push(`${r.date} sürümü: ${j.captureDate?'çekim '+j.captureDate:'çekim tarihi kaydı yok'}${j.provider?' · '+j.provider:''}${j.resolutionM?' · '+nTR(j.resolutionM,2)+' m çözünürlük':''}${j.accuracyM?' · ±'+nTR(j.accuracyM)+' m':''}`)}catch(e){out.push(`${r.date}: ${e.message}`)}}
 state('wbStatus',`📅 ${p[0].toFixed(5)}, ${p[1].toFixed(5)}\n`+out.join('\n')+'\nKaynak: Esri World Imagery Metadata')});

// ---------- 6) Güneş / gölge ----------
function localInputNow(){const d=new Date(Date.now()-new Date().getTimezoneOffset()*6e4);return d.toISOString().slice(0,16)}
$('sunTime').value=localInputNow();
function drawSun(p){OL.sun.clearLayers();const t=new Date($('sunTime').value),h=Number($('sunHeight').value)||10,s=OC.shadow(t,p[0],p[1],h);
 L.circleMarker(p,{radius:6,color:'#fff',fillColor:'#ffd36a',fillOpacity:1,weight:2}).addTo(OL.sun);
 const ray=(az,len,col,dash)=>{const d=len/111320,a=az*Math.PI/180;L.polyline([p,[p[0]+d*Math.cos(a),p[1]+d*Math.sin(a)/Math.cos(p[0]*Math.PI/180)]],{color:col,weight:3,dashArray:dash}).addTo(OL.sun)};
 ray(s.azimuth,800,'#ffd36a','6 6');
 if(s.night){state('sunStatus',`${t.toLocaleString('tr-TR')}: güneş ufkun altında (yükseklik ${nTR(s.altitude)}°). Gölge yok.`);return}
 ray(s.shadowAzimuth,Math.min(2000,Math.max(60,s.shadowLength*8)),'#1b1b2f');
 state('sunStatus',`${t.toLocaleString('tr-TR')} (bilgisayar saat dilimi) · güneş azimutu ${nTR(s.azimuth)}° · yükseklik ${nTR(s.altitude)}°\nGölge yönü ${nTR(s.shadowAzimuth)}° · ${h} m nesnenin gölgesi ${nTR(s.shadowLength)} m (oran ${nTR(s.ratio,2)})\nSarı kesik çizgi: güneş yönü · koyu çizgi: gölge yönü. Hesap SunCalc/NOAA yaklaşımıdır (±0,5°).`)}
let sunPoint=null;
$('sunPick').onclick=()=>placeOrPick('sunStatus','Gölge analiz noktasına tıkla',p=>{sunPoint=p;drawSun(p)});
$('sunTime').onchange=()=>{if(sunPoint)drawSun(sunPoint)};$('sunHeight').onchange=()=>{if(sunPoint)drawSun(sunPoint)};
$('sunFind').onclick=()=>{if(!sunPoint){state('sunStatus','Önce noktayı seç.',true);return}const az=Number($('sunShadowAz').value),ratio=$('sunRatio').value?Number($('sunRatio').value):null;if(!Number.isFinite(az)){state('sunStatus','Fotoğrafta ölçtüğün gölge yönünü (derece, kuzeyden saat yönünde) gir.',true);return}
 const d=new Date($('sunTime').value);const day=Date.UTC(d.getFullYear(),d.getMonth(),d.getDate())-3*3600e3;const r=OC.shadowTimes(day,sunPoint[0],sunPoint[1],az,4,ratio,0.15);
 state('sunStatus',r.length?`Gölge yönü ${az}°${ratio?` ve oran ${ratio}`:''} ile uyumlu saatler (${d.toLocaleDateString('tr-TR')}, TSİ):\n`+r.map(x=>`• ${new Date(x.start).toLocaleTimeString('tr-TR',{timeZone:'Europe/Istanbul',hour:'2-digit',minute:'2-digit'})}–${new Date(x.end).toLocaleTimeString('tr-TR',{timeZone:'Europe/Istanbul',hour:'2-digit',minute:'2-digit'})} (en iyi ${new Date(x.best).toLocaleTimeString('tr-TR',{timeZone:'Europe/Istanbul',hour:'2-digit',minute:'2-digit'})})`).join('\n')+'\nTarih bilinmiyorsa farklı günler dene; yön ölçüm hatası ±4° kabul edildi.':'Bu gün için uyumlu saat bulunamadı (gece, yanlış yön ya da tarih farklı olabilir).')};

// ---------- 7) Fotoğraf EXIF ----------
let lastExif=null;
$('exifFile').onchange=async e=>{const f=e.target.files[0];if(!f)return;const x=OC.parseExif(await f.arrayBuffer());lastExif=x&&x.ok?Object.assign({file:f},x):null;
 if(!x.ok){state('exifStatus',`${f.name}: ${x.error}`,true);return}
 const lines=[`${f.name} · ${nTR(f.size/1024,0)} KB`,`Kamera: ${x.make||'—'} ${x.model||''}`,`Çekim (cihaz saati): ${x.dateTimeOriginal||x.dateTime||'—'}${x.offsetTimeOriginal?' '+x.offsetTimeOriginal:''}`,`Yazılım: ${x.software||'—'}`];
 if(x.gps){lines.push(`GPS: ${x.gps.lat.toFixed(6)}, ${x.gps.lon.toFixed(6)}${x.gps.alt!=null?' · irtifa '+nTR(x.gps.alt)+' m':''}${x.gps.direction!=null?' · yön '+nTR(x.gps.direction)+'°':''}`);ensure2D();
  L.marker([x.gps.lat,x.gps.lon]).bindPopup(`<b>📷 ${esc(f.name)}</b><br>EXIF GPS konumu · ${esc(x.dateTimeOriginal||'')}<br><small>EXIF kolayca değiştirilebilir; bağımsız doğrulama gerekir.</small>`).addTo(OL.sun);map.setView([x.gps.lat,x.gps.lon],15)}else lines.push('GPS bilgisi yok.');
 lines.push('Dosya yalnız bu tarayıcıda okundu, hiçbir yere gönderilmedi. EXIF değiştirilebilir; tek başına kanıt değildir.');state('exifStatus',lines.join('\n'))};
$('exifToCase').onclick=()=>{if(!lastExif){state('exifStatus','Önce EXIF\'li bir JPEG seç.',true);return}caseUploadFile(lastExif.file,lastExif.gps?[lastExif.gps.lat,lastExif.gps.lon]:null,`EXIF: ${lastExif.make||''} ${lastExif.model||''} ${lastExif.dateTimeOriginal||''}`.trim())};

// ---------- 8) Görüş alanı ----------
const demCache=new Map();
async function demTile(z,x,y){const k=z+'/'+x+'/'+y;if(demCache.has(k))return demCache.get(k);const p=(async()=>{const r=await fetch(`https://tiles.mapterhorn.com/${z}/${x}/${y}.webp`);if(!r.ok)throw Error('DEM karosu HTTP '+r.status);const bmp=await createImageBitmap(await r.blob());const c=new OffscreenCanvas(bmp.width,bmp.height),g=c.getContext('2d');g.drawImage(bmp,0,0);return {w:bmp.width,h:bmp.height,d:g.getImageData(0,0,bmp.width,bmp.height).data}})();demCache.set(k,p);if(demCache.size>80)demCache.delete(demCache.keys().next().value);return p}
const tileXY=(lat,lon,z)=>{const n=2**z,x=(lon+180)/360*n,s=Math.sin(lat*Math.PI/180),y=(0.5-Math.log((1+s)/(1-s))/(4*Math.PI))*n;return [x,y]};
$('vsPick').onclick=()=>placeOrPick('vsStatus','Gözlem noktasına tıkla',async p=>{const R=Number($('vsR').value)*1000,obsH=Number($('vsH').value)||2,z=12;state('vsStatus','Yükseklik karoları (Mapterhorn) indiriliyor…');OL.view.clearLayers();
 try{const dLat=R/110540,dLon=R/(111320*Math.cos(p[0]*Math.PI/180));const [x0,y0]=tileXY(p[0]+dLat,p[1]-dLon,z),[x1,y1]=tileXY(p[0]-dLat,p[1]+dLon,z);const tiles=new Map();
  for(let x=Math.floor(x0);x<=Math.floor(x1);x++)for(let y=Math.floor(y0);y<=Math.floor(y1);y++)tiles.set(x+'/'+y,await demTile(z,x,y));
  const sampler=(lat,lon)=>{const [tx,ty]=tileXY(lat,lon,z),t=tiles.get(Math.floor(tx)+'/'+Math.floor(ty));if(!t)return NaN;const px=Math.min(t.w-1,Math.floor((tx-Math.floor(tx))*t.w)),py=Math.min(t.h-1,Math.floor((ty-Math.floor(ty))*t.h)),i=(py*t.w+px)*4;return OC.terrarium(t.d[i],t.d[i+1],t.d[i+2])};
  const v=OC.viewshed(sampler,{lat:p[0],lon:p[1]},{observerH:obsH,targetH:2,radiusM:R,rays:720,stepM:Math.max(15,R/400),grid:201});if(!v.ok)throw Error(v.error);
  const c=document.createElement('canvas');c.width=c.height=v.grid;const g=c.getContext('2d'),img=g.createImageData(v.grid,v.grid);
  for(let i=0;i<v.vis.length;i++){const s=v.vis[i];if(s<0)continue;img.data[i*4]=s?40:230;img.data[i*4+1]=s?220:40;img.data[i*4+2]=s?120:60;img.data[i*4+3]=s?110:90}
  g.putImageData(img,0,0);L.imageOverlay(c.toDataURL(),v.bounds,{opacity:.85,interactive:false}).addTo(OL.view);L.circleMarker(p,{radius:6,color:'#fff',fillColor:'#2ad18c',fillOpacity:1,weight:2}).addTo(OL.view);L.circle(p,{radius:R,color:'#2ad18c',weight:1,fill:false,dashArray:'4 6'}).addTo(OL.view);
  state('vsStatus',`Gözlem yüksekliği: arazi ${nTR(v.observerElev,0)} m + ${obsH} m · yarıçap ${R/1000} km · görünür oran ≈ %${nTR(v.visibleRatio*100,0)}\nYeşil: görünür (hedef 2 m) · kırmızı: arazi ile kapalı. Bina/ağaç örtüsü hesaba katılmaz (yalnız çıplak arazi, ~15–30 m DEM). Kaynak: © Mapterhorn yükseklik verisi.`)}catch(e){state('vsStatus','Görüş alanı hesaplanamadı: '+e.message,true)}});
$('vsClear').onclick=()=>{OL.view.clearLayers();state('vsStatus','Temizlendi.')};

// ---------- 9) Ölçüm ve koordinatlar ----------
let measPts=[],measKind=null;
function measDraw(){OL.meas.clearLayers();if(!measPts.length)return;for(const p of measPts)L.circleMarker(p,{radius:4,color:'#fff',fillColor:'#ff4fd8',fillOpacity:1,weight:1}).addTo(OL.meas);
 if(measKind==='area'&&measPts.length>2)L.polygon(measPts,{color:'#ff4fd8',weight:2,fillOpacity:.15}).addTo(OL.meas);else if(measPts.length>1)L.polyline(measPts,{color:'#ff4fd8',weight:3}).addTo(OL.meas);
 const len=OC.pathLength(measKind==='area'?[...measPts,measPts[0]]:measPts),area=measKind==='area'?OC.polygonArea(measPts):0;
 state('measStatus',`${measKind==='area'?'Alan':'Mesafe'} · ${measPts.length} nokta · ${measKind==='area'?'çevre':'uzunluk'} ${len>=1000?nTR(len/1000,2)+' km':nTR(len,0)+' m'}${measKind==='area'?` · alan ${area>=1e6?nTR(area/1e6,3)+' km²':nTR(area,0)+' m²'} (${nTR(area/1e4,2)} ha)`:''}\nHaritaya tıklayarak nokta ekle · “Bitir” veya Esc.`)}
function startMeasure(kind){ensure2D();measKind=kind;measPts=[];measDraw();map.getContainer().style.cursor='crosshair';toolHandler=ll=>{measPts.push([ll.lat,ll.lng]);measDraw();startMeasureKeep()};state('measStatus','Haritaya tıklayarak nokta ekle.')}
function startMeasureKeep(){toolHandler=ll=>{measPts.push([ll.lat,ll.lng]);measDraw();startMeasureKeep()}}
function finishMeasure(silent){if(measKind){toolHandler=null;map.getContainer().style.cursor='';if(!silent)measDraw();measKind=measKind&&measPts.length?measKind:null}}
$('measLine').onclick=()=>startMeasure('line');$('measArea').onclick=()=>startMeasure('area');$('measDone').onclick=()=>finishMeasure(false);
$('measClear').onclick=()=>{toolHandler=null;map.getContainer().style.cursor='';measPts=[];measKind=null;OL.meas.clearLayers();state('measStatus','Temizlendi.')};
$('measRing').onclick=()=>placeOrPick('measStatus','Menzil halkası merkezine tıkla',p=>{const rs=String($('ringKm').value).split(/[;, ]+/).map(Number).filter(x=>x>0&&x<=2000).slice(0,6);for(const r of rs)L.circle(p,{radius:r*1000,color:'#ff4fd8',weight:2,fill:false}).bindTooltip(nTR(r)+' km',{permanent:true,direction:'top',className:'ringLabel'}).addTo(OL.meas);L.circleMarker(p,{radius:4,color:'#ff4fd8'}).addTo(OL.meas);state('measStatus',`Menzil halkaları: ${rs.join(', ')} km · merkez ${p[0].toFixed(5)}, ${p[1].toFixed(5)}`)});
function coordText(lat,lon){const u=OC.toUTM(lat,lon);return `Ondalık: ${lat.toFixed(6)}, ${lon.toFixed(6)}\nDMS: ${OC.toDMS(lat,true)} ${OC.toDMS(lon,false)}\nUTM: ${u?u.zone+u.band+' '+u.easting.toFixed(0)+' '+u.northing.toFixed(0):'—'}\nMGRS (askerî): ${OC.toMGRSMil(lat,lon)||'—'}`}
$('coordGo').onclick=()=>{const p=OC.parseCoord($('coordIn').value);if(!p){state('coordOut','Biçim anlaşılamadı. Örnekler: 36.7166, 37.1146 · 36°43\'0"K 37°6\'52"D · 37S 510000 4063000 · MGRS 37SCA 59900-55885 (boşluk/tire serbest; 2–10 rakam). MGRS\'de I ve O harfi yoktur; 100 km kare harfleri bölge bandıyla uyuşmalıdır.',true);return}
 state('coordOut',(p.mgrs?`Girilen MGRS: ${p.mgrs} · hassasiyet ${p.precisionM>=1000?nTR(p.precisionM/1000)+' km':nTR(p.precisionM)+' m'} kare${p.precisionM>1?' (merkezi gösterildi)':''}\n`:'')+coordText(p.lat,p.lon));ensure2D();
 if(p.mgrs&&p.precisionM>=10){const u=OC.toUTM(p.lat,p.lon),h=p.precisionM/2,sq=[[-h,-h],[h,-h],[h,h],[-h,h]].map(([dx,dy])=>{const q=OC.fromUTM(u.zone,u.hemisphere,u.easting+dx,u.northing+dy);return [q.lat,q.lon]});OL.meas.addLayer(L.polygon(sq,{color:'#ff4fd8',weight:1,dashArray:'4 4',fillOpacity:.06}).bindTooltip(p.mgrs+' karesi'))}map.setView([p.lat,p.lon],Math.max(map.getZoom(),13));OL.meas.addLayer(L.circleMarker([p.lat,p.lon],{radius:7,color:'#fff',fillColor:'#ff4fd8',fillOpacity:1,weight:2}));resolvePlace(p.lat,p.lon)};
if(map)map.on('click',e=>{if(!toolHandler)state('coordOut',coordText(e.latlng.lat,e.latlng.lng))});

// ---------- 10) Uydu geçişi ----------
const PASS_SATS={'SENTINEL-2A':145,'SENTINEL-2B':145,'SENTINEL-2C':145,'LANDSAT 8':92.5,'LANDSAT 9':92.5,'SENTINEL-1A':125,'SENTINEL-1C':125,'SENTINEL-1D':125};
// Çevik (yönlendirilebilir) Türk optik uyduları: sabit şerit yok; ±30° eğik bakış varsayımıyla erişim koridoru (≈ yükseklik × tan30°).
const AGILE_SATS={'GOKTURK 1A':390,'GOKTURK 2':395,'IMECE':390};
let resourceTLE=null,resourceAt=0;
$('passPick').onclick=()=>placeOrPick('passStatus','Geçiş tahmini yapılacak noktaya tıkla',async p=>{if(!window.satellite){state('passStatus','satellite.js yüklenemedi (internet/CDN).',true);return}state('passStatus','Yörünge verisi (yer gözlem + Türk uyduları) alınıyor…');OL.pass.clearLayers();
 try{if(!resourceTLE||Date.now()-resourceAt>(resourceTLE.partial?30:120)*60e3){const list=[];let partial=false,notes=[];for(const g of ['resource','turkey']){try{const d=(await jsonFetch('/api/satellites?group='+g,60000)).data;list.push(...(Array.isArray(d)?d:(d.sats||[])));if(d.partial||d.stale)partial=true;if(d.note)notes.push(d.note)}catch(e){notes.push(g+': '+e.message);partial=true}}resourceTLE=list;resourceTLE.partial=partial;resourceAt=Date.now();if(notes.length)state('passStatus','⚠ '+notes.join('\n'))}const hours=Number($('passHours').value),now=Date.now(),rows=[];
  for(const name of $('passSat').value==='all'?Object.keys(PASS_SATS):[$('passSat').value]){const t=resourceTLE.find(x=>String(x.OBJECT_NAME).trim().toUpperCase()===name);if(!t){rows.push({name,missing:true});continue}
   const rec=satellite.twoline2satrec(t.TLE_LINE1,t.TLE_LINE2);const prop=ms=>{const d=new Date(ms),pv=satellite.propagate(rec,d);if(!pv.position||typeof pv.position!=='object')return null;const g=satellite.eciToGeodetic(pv.position,satellite.gstime(d));return {lat:satellite.degreesLat(g.latitude),lon:satellite.degreesLong(g.longitude),altKm:g.height}};
   for(const ps of OC.findPasses(prop,{lat:p[0],lon:p[1]},now,hours,15,PASS_SATS[name]||AGILE_SATS[name]))rows.push(Object.assign({name},ps))}
  rows.sort((a,b)=>(a.closest||0)-(b.closest||0));L.circleMarker(p,{radius:6,color:'#fff',fillColor:'#b79bff',fillOpacity:1,weight:2}).addTo(OL.pass);
  const opt=n=>n.startsWith('SENTINEL-1')?'radar; bulut/gece etkilemez':AGILE_SATS[n]?'optik, çevik; erişim ±30° eğik bakış':'optik';
  state('passStatus',`${p[0].toFixed(4)}, ${p[1].toFixed(4)} · önümüzdeki ${hours} saat · görüntüleme şeridi içinde kalan geçişler (TSİ):\n`+(rows.filter(r=>!r.missing).map(r=>`• ${new Date(r.closest).toLocaleString('tr-TR',{timeZone:'Europe/Istanbul',day:'2-digit',month:'2-digit',hour:'2-digit',minute:'2-digit'})} · ${r.name} (${opt(r.name)}) · iz uzaklığı ${nTR(r.minKm,0)} km${opt(r.name).startsWith('optik')?(r.daylight?' · gündüz':' · ⚠ gece/düşük güneş'):''}`).join('\n')||'Bu sürede şerit içinde geçiş yok.')+(rows.some(r=>r.missing)?'\nTLE bulunamayan: '+rows.filter(r=>r.missing).map(r=>r.name).join(', '):'')+
   '\nNot: geçiş = uydunun izi şeridin içinde. Görüntü alınıp alınmadığı uydunun çekim planına bağlıdır (Sentinel-2 yalnız kara/gündüz); Göktürk/İMECE görev planlıdır, erişim koridoru yalnız olanaklı çekim penceresidir. Kesin çekim garantisi değildir. Kaynak: TLE (CelesTrak; erişilemezse yedek) + SGP4.')}catch(e){state('passStatus','Geçiş tahmini yapılamadı: '+e.message,true)}});

// ---------- 16) Kule / nokta çevresi nüfus ----------
// v6.5: halka (jeodezik) + “en yakın kule bölgesi” (Voronoi) — /api/tower-population, WorldPop.
const kTR=v=>Math.round(v).toLocaleString('tr-TR');
function towerNeighbors(lat,lon,R){const out=[],seen=new Set();
 const add=(a,b)=>{if(!Number.isFinite(a)||!Number.isFinite(b))return;const k=a.toFixed(5)+','+b.toFixed(5);if(seen.has(k)||OC.hav([lat,lon],[a,b])>2*R*1000)return;seen.add(k);out.push([a,b])};
 for(const t of towerList||[])if(t.certain)add(t.lat,t.lon);
 for(const t of (typeof twResult!=='undefined'&&twResult&&twResult.list)||[])if(t.certain)add(t.lat,t.lon);
 for(const c of (ocidData&&ocidData.items)||[])if(c.count>0)add(c.lat,c.lon);
 return out.slice(0,300)}
async function fetchTowerPop(lat,lon,isTower){const R=Number($('popRadius').value);
 return postJSON('/api/tower-population',{lat,lon,radiusKm:R,neighbors:isTower?towerNeighbors(lat,lon,R):[]})}
function drawTowerPop(j,label,isTower){OL.popc.clearLayers();ensure2D();const p=[j.lat,j.lon],R=j.radiusKm;
 for(const r of j.rings||[])if(r.toKm<=R+1e-9)L.circle(p,{radius:r.toKm*1000,color:'#e9a6ff',weight:r.toKm===R?2:1,dashArray:'6 5',fill:false,interactive:false}).bindTooltip(nTR(r.toKm)+' km · '+kTR(r.cumulative),{permanent:r.toKm===R,direction:'top',className:'ringLabel'}).addTo(OL.popc);
 const s=j.service;if(isTower&&s&&s.ring&&s.neighborsUsed>0)L.polygon(s.ring.map(([lo,la])=>[la,lo]),{color:'#ffd27a',weight:2,fillColor:'#ffbf3f',fillOpacity:.12}).bindTooltip(`${esc(label)} · en yakın kule bölgesi ≈ ${kTR(s.population)} kişi`).addTo(OL.popc)}
function towerPopShort(j,isTower){const R=j.radiusKm,s=j.service,rows=[];
 if(j.circlePopulation!=null)rows.push(`👥 <b>${nTR(R)} km içinde ≈ ${kTR(j.circlePopulation)} kişi</b>`);
 if(isTower&&s)rows.push(s.neighborsUsed>0?`📡 Bu kuleye en yakın bölge (${nTR(R)} km, ${s.neighborsUsed} komşu kule): <b>≈ ${kTR(s.population)} kişi</b> · ${nTR(s.areaKm2,1)} km²`:`📡 Yakında yüklü başka kule yok: en yakın kule bölgesi = ${nTR(R)} km daire`);
 if(j.rings)rows.push('<small>'+j.rings.map(r=>`${nTR(r.fromKm)}–${nTR(r.toKm)} km: ${kTR(r.population)}`).join(' · ')+'</small>');
 for(const w of j.warnings||[])rows.push(`<small class="warn">⚠ ${esc(w)}</small>`);
 rows.push(`<small>WorldPop ${j.dataYear} · 100 m model, gece nüfusu; abone/telefon sayısı değildir.</small>`);return rows.join('<br>')}
function towerPopLong(j,label,isTower){const R=j.radiusKm,s=j.service,L2=[`${label} · ${j.lat.toFixed(5)}, ${j.lon.toFixed(5)} · ${OC.toMGRSMil(j.lat,j.lon)||''}`];
 if(j.circlePopulation!=null)L2.push(`${nTR(R)} km yarıçap (yer yüzeyinde ölçülen daire): ≈ ${kTR(j.circlePopulation)} kişi`);
 if(j.rings){L2.push('Halkalar (aralık · kümülatif):');for(const r of j.rings)L2.push(`  ${nTR(r.fromKm)}–${nTR(r.toKm)} km: ${kTR(r.population)} · toplam ${kTR(r.cumulative)}`)}
 if(isTower&&s)L2.push(s.neighborsUsed>0?`En yakın kule bölgesi (Voronoi ∩ ${nTR(R)} km): ≈ ${kTR(s.population)} kişi · ${nTR(s.areaKm2,2)} km² · yoğunluk ≈ ${kTR(s.density)} kişi/km² · ${s.neighborsUsed} komşu kule (haritada yüklü OSM kesin yapılar + OpenCellID siteleri)`:`En yakın kule bölgesi: ${nTR(R)} km içinde haritada yüklü başka kule yok; bölge daireyle aynı. Komşu kuleleri hesaba katmak için önce OSM haberleşme katmanını, taramayı veya OpenCellID'yi aç.`);
 for(const w of j.warnings||[])L2.push('⚠ '+w);
 L2.push(`Kaynak: ${j.dataSource} · ${fmtTR(j.fetched)}`,j.notice);return L2.join('\n')}
async function circlePopulation(p,label,isTower){const rkm=Number($('popRadius').value);state('popCircleStatus',`${label}: ${rkm} km için WorldPop sorgulanıyor…`);
 try{const j=await fetchTowerPop(p[0],p[1],isTower);drawTowerPop(j,label,isTower);state('popCircleStatus',towerPopLong(j,label,isTower),!!(j.warnings&&j.warnings.length))}catch(e){state('popCircleStatus','Nüfus sorgusu başarısız: '+e.message,true)}}
// Açılır penceredeki <div class="tpop"> kule seçilince (pencere açılınca) kendiliğinden doldurulur.
const tpopHTML=(lat,lon,label)=>`<div class="tpop" data-lat="${lat}" data-lon="${lon}" data-label="${esc(label)}">👥 Çevre nüfusu hesaplanıyor…</div>`;
if(map)map.on('popupopen',async e=>{const root=e.popup.getElement(),el=root&&root.querySelector('.tpop'),R=$('popRadius').value;if(!el||el.dataset.busy||el.dataset.r===R)return;el.dataset.busy='1';
 const lat=+el.dataset.lat,lon=+el.dataset.lon,label=el.dataset.label||'Haberleşme yapısı';let ok=false;
 try{const j=await fetchTowerPop(lat,lon,true);el.innerHTML=towerPopShort(j,true)+`<br><button class="mini" onclick="towerPopulation(${lat},${lon})">Ayrıntı ve haritada göster</button>`;el.dataset.r=String(j.radiusKm);ok=true;drawTowerPop(j,label,true);state('popCircleStatus',towerPopLong(j,label,true));$('dPop').open=true}
 catch(err){el.innerHTML=`<span class="error">Nüfus alınamadı: ${esc(err.message)}</span> <button class="mini" onclick="towerPopulation(${lat},${lon})">Yeniden dene</button>`}
 finally{delete el.dataset.busy;const c=root.querySelector('.leaflet-popup-content');
  // Sonuç pencerenin kalıcı içeriğine yazılır (yeniden açınca anında görünür; yarıçap değişince yeniden hesaplanır). Hata kalıcı yazılmaz.
  if(ok&&c&&e.popup.isOpen())e.popup.setContent(c.innerHTML);else if(e.popup.isOpen())e.popup._updateLayout&&(e.popup._updateLayout(),e.popup._updatePosition())}});
window.towerPopulation=(lat,lon)=>{$('osintCard').scrollIntoView({behavior:'smooth'});$('dPop').open=true;circlePopulation([lat,lon],'Haberleşme yapısı',true)};
$('popCircleSel').onclick=()=>placeOrPick('popCircleStatus','Nüfusu ölçülecek merkeze tıkla',p=>circlePopulation(p,'Seçilen nokta',false));
$('popCircleClear').onclick=()=>{OL.popc.clearLayers();state('popCircleStatus','Temizlendi.')};

// ---------- 15) Vaka dosyası ----------
let cases=[];const curCase=()=>cases.find(c=>c.id===$('caseSel').value);
function renderCases(keep){const s=$('caseSel'),cur=keep||s.value;s.replaceChildren();if(!cases.length)s.add(new Option('Önce vaka oluştur',''));for(const c of cases)s.add(new Option(`${c.name} (${c.items.length})`,c.id));if(cur&&cases.some(c=>c.id===cur))s.value=cur;renderItems()}
function renderItems(){const c=curCase(),box=$('caseItems');box.replaceChildren();OL.cases.clearLayers();if(!c){state('caseStatus','Vaka yok. “Yeni vaka” ile başla.');return}
 for(const it of c.items.slice().reverse()){const row=document.createElement('div');row.className='caseRow';const ic={note:'📝',place:'📍',link:'🔗',file:'📎',layer:'🗺'}[it.type]||'•';
  const head=document.createElement('div');head.innerHTML=`${ic} <b>${esc(it.title)}</b> <span class="sub">${fmtTR(it.at)}</span>`;row.append(head);
  const meta=[];if(it.source)meta.push('Kaynak: '+esc(it.source));if(Number.isFinite(it.lat))meta.push(`${it.lat.toFixed(5)}, ${it.lon.toFixed(5)}`);if(it.sha256)meta.push('SHA256 '+it.sha256.slice(0,16)+'…');if(it.size)meta.push(nTR(it.size/1024,0)+' KB');
  const m=document.createElement('div');m.className='sub';m.innerHTML=meta.join(' · ')+(it.note?'<br>'+esc(it.note).slice(0,400):'')+(it.url?`<br><a class="footlink" target="_blank" rel="noopener noreferrer" href="${goodURL(it.url)}">${esc(it.url).slice(0,90)}</a>`:'')+(it.type==='file'?`<br><a class="footlink" target="_blank" href="/api/evidence?sha=${it.sha256}">Kanıt dosyasını aç</a>`:'');row.append(m);
  const btns=document.createElement('div');btns.className='btns';if(Number.isFinite(it.lat)){const b=document.createElement('button');b.className='mini';b.textContent='Haritada';b.onclick=()=>{ensure2D();map.setView([it.lat,it.lon],Math.max(map.getZoom(),14))};btns.append(b)}
  const del=document.createElement('button');del.className='mini';del.textContent='Sil';del.onclick=async()=>{if(!confirm('Kayıt vakadan silinsin mi? (Kanıt dosyası diskte kalır)'))return;cases=await postJSON('/api/cases',{op:'remove',caseId:c.id,itemId:it.id});renderCases(c.id)};btns.append(del);row.append(btns);box.append(row);
  if(Number.isFinite(it.lat)&&$('caseOnMap').checked)L.circleMarker([it.lat,it.lon],{radius:7,color:'#0b1e32',fillColor:'#4ecbf2',fillOpacity:.95,weight:2}).bindTooltip(ic+' '+esc(it.title)).addTo(OL.cases)}
 state('caseStatus',`“${c.name}” · ${c.items.length} kayıt · oluşturma ${fmtTR(c.created)} · son değişiklik ${fmtTR(c.updated)}. Veriler yalnız bu bilgisayarda.`)}
async function loadCases(){try{cases=await apiJSON('/api/cases');renderCases()}catch(e){state('caseStatus','Vakalar okunamadı: '+e.message,true)}}
$('caseSel').onchange=()=>renderItems();$('caseOnMap').onchange=renderItems;
$('caseNew').onclick=async()=>{const n=prompt('Yeni vaka adı:');if(!n||!n.trim())return;try{const before=new Set(cases.map(c=>c.id));cases=await postJSON('/api/cases',{op:'create',name:n});renderCases((cases.find(c=>!before.has(c.id))||{}).id)}catch(e){state('caseStatus',e.message,true)}};
$('caseRename').onclick=async()=>{const c=curCase();if(!c)return;const n=prompt('Yeni ad:',c.name);if(!n)return;try{cases=await postJSON('/api/cases',{op:'rename',caseId:c.id,name:n});renderCases(c.id)}catch(e){state('caseStatus',e.message,true)}};
$('caseDelete').onclick=async()=>{const c=curCase();if(!c||!confirm(`“${c.name}” vakası ve ${c.items.length} kaydı silinsin mi? Kanıt dosyaları diskte kalır.`))return;try{cases=await postJSON('/api/cases',{op:'delete',caseId:c.id});renderCases()}catch(e){state('caseStatus',e.message,true)}};
async function caseAdd(item){const c=curCase();if(!c){state('caseStatus','Önce bir vaka oluştur veya seç.',true);$('caseCard').scrollIntoView({behavior:'smooth'});return}
 try{cases=await postJSON('/api/cases',{op:'add',caseId:c.id,item});renderCases(c.id);state('caseStatus',`✔ “${item.title}” vakaya eklendi.`)}catch(e){state('caseStatus','Eklenemedi: '+e.message,true)}}
$('caseAddPlace').onclick=()=>{if(!selectedPlace||!Number.isFinite(selectedPlace.lat)){state('caseStatus','Önce haritadan bir yer seç.',true);return}const d=selectedPlace.raw||{};caseAdd({type:'place',title:selectedPlace.name||'Seçilen yer',lat:selectedPlace.lat,lon:selectedPlace.lon,note:d.display_name||'',source:'OpenStreetMap / Nominatim'})};
$('caseAddNote').onclick=()=>{const t=prompt('Not başlığı:');if(!t)return;const n=prompt('Not (kaynak ve tarih eklemen önerilir):')||'';caseAdd({type:'note',title:t,note:n})};
$('caseAddLink').onclick=()=>{const u=$('caseUrl').value.trim();if(!/^https?:\/\//i.test(u)){state('caseStatus','http/https bağlantı gir.',true);return}caseAdd({type:'link',title:prompt('Bağlantı başlığı:',u)||u,url:u,source:new URL(u).hostname})};
async function caseUploadFile(file,pt,note){const c=curCase();if(!c){state('caseStatus','Önce bir vaka oluştur veya seç.',true);return}if(file.size>12e6){state('caseStatus','Dosya 12 MB\'tan büyük',true);return}state('caseStatus','Kanıt yükleniyor, SHA256 hesaplanıyor…');
 const b64=await new Promise((res,rej)=>{const r=new FileReader();r.onload=()=>res(String(r.result).split(',')[1]);r.onerror=rej;r.readAsDataURL(file)});
 try{const j=await postJSON('/api/evidence',{caseId:c.id,name:file.name,note:note||'',dataBase64:b64,lat:pt?pt[0]:undefined,lon:pt?pt[1]:undefined,source:'Yerel dosya'});cases=j.cases;renderCases(c.id);state('caseStatus',`✔ Kanıt kaydedildi · ${j.item.mime} · SHA256 ${j.item.sha256}`)}catch(e){state('caseStatus','Kanıt yüklenemedi: '+e.message,true)}}
$('caseFile').onchange=e=>{const f=e.target.files[0];if(f)caseUploadFile(f,selectedPlace&&$('useSelected').checked?[selectedPlace.lat,selectedPlace.lon]:null,'');e.target.value=''};
$('caseArchiveCheck').onclick=async()=>{const u=$('caseUrl').value.trim();state('caseStatus','Wayback Machine sorgulanıyor…');try{const j=await apiJSON('/api/archive?url='+encodeURIComponent(u));state('caseStatus',j.found?`Arşiv kopyası var: ${fmtTR(j.timestamp)} · ${j.snapshot}`:'Bu bağlantının Wayback Machine kopyası bulunamadı.');if(j.found)$('caseUrl').dataset.snapshot=j.snapshot}catch(e){state('caseStatus',e.message,true)}};
$('caseArchiveSave').onclick=async()=>{const u=$('caseUrl').value.trim();if(!confirm(`Bu bağlantı Internet Archive'a (web.archive.org) gönderilecek ve HERKESE AÇIK olarak arşivlenecek:\n\n${u}\n\nDevam edilsin mi?`))return;state('caseStatus','Arşivleniyor (1–2 dakika sürebilir)…');
 try{const j=await postJSON('/api/archive',{url:u});const c=curCase();if(c)await caseAdd({type:'link',title:'Arşiv: '+u.slice(0,150),url:j.snapshot,source:'Internet Archive Wayback Machine',note:'Özgün bağlantı: '+u+' · arşiv zamanı '+j.timestamp});state('caseStatus',`✔ Arşivlendi: ${j.snapshot}`)}catch(e){state('caseStatus',e.message,true)}};
function download(name,text,type){const a=document.createElement('a'),u=URL.createObjectURL(new Blob([text],{type}));a.href=u;a.download=name;a.click();setTimeout(()=>URL.revokeObjectURL(u),2000)}
const safeName=s=>String(s).replace(/[^\p{L}\p{N}_-]+/gu,'_').slice(0,60);
$('caseExpGeo').onclick=()=>{const c=curCase();if(c)download(safeName(c.name)+'.geojson',JSON.stringify(OC.caseToGeoJSON(c),null,2),'application/geo+json')};
$('caseExpKml').onclick=()=>{const c=curCase();if(c)download(safeName(c.name)+'.kml',OC.caseToKML(c),'application/vnd.google-earth.kml+xml')};
$('caseReport').onclick=()=>{const c=curCase();if(!c)return;const rows=c.items.map(i=>`<tr><td>${fmtTR(i.at)}</td><td>${esc(i.type)}</td><td><b>${esc(i.title)}</b>${i.note?'<br>'+esc(i.note):''}</td><td>${Number.isFinite(i.lat)?i.lat.toFixed(6)+', '+i.lon.toFixed(6):'—'}</td><td>${esc(i.source||'')}${i.url?'<br><a href="'+goodURL(i.url)+'">'+esc(i.url)+'</a>':''}</td><td style="font-family:monospace;font-size:10px">${esc(i.sha256||'')}</td></tr>`).join('');
 download(safeName(c.name)+'-rapor.html',`<!doctype html><html lang="tr"><meta charset="utf-8"><title>${esc(c.name)} — OSINT Atlas TR vaka raporu</title><style>body{font:13px Segoe UI,Arial;margin:24px;color:#111}table{border-collapse:collapse;width:100%}td,th{border:1px solid #bbb;padding:6px;vertical-align:top}th{background:#eef}</style><h1>${esc(c.name)}</h1><p>OSINT Atlas TR v6.1 vaka raporu · oluşturma ${fmtTR(new Date().toISOString())} · vaka açılışı ${fmtTR(c.created)} · ${c.items.length} kayıt</p><p><b>Yöntem notu:</b> Kayıtlar açık kaynaklardan alınmıştır; her kaydın kaynağı ve alınma zamanı belirtilmiştir. SHA256, kanıt dosyasının (veya metin kaydının) bu rapor anındaki içerik özetidir. Otomatik çıkarılan veriler (GDELT, ADS-B göstergeleri) bağımsız doğrulama gerektirir.</p><table><tr><th>Kayıt zamanı</th><th>Tür</th><th>İçerik</th><th>Koordinat</th><th>Kaynak</th><th>SHA256</th></tr>${rows}</table></html>`,'text/html')};
$('caseImport').onchange=async e=>{const f=e.target.files[0];if(!f)return;const t=await f.text();let pts=[];try{pts=/\.kml$/i.test(f.name)?OC.parseKML(t):OC.parseGeoJSONPoints(JSON.parse(t))}catch{state('caseStatus','Dosya okunamadı (KML veya GeoJSON).',true);return}
 if(!pts.length){state('caseStatus','Dosyada nokta bulunamadı.',true);return}if(pts.length>300&&!confirm(pts.length+' nokta eklenecek. Devam?'))return;for(const p of pts.slice(0,2000))await caseAdd({type:'place',title:p.title,note:p.note,url:p.url||'',lat:p.lat,lon:p.lon,source:'İçe aktarma: '+f.name});e.target.value=''};


// ---------- v6.1: Yerel AI her katmanda (kanıt = ekrandaki kayıtlar; özet sayı/il adına göre doğrulanır) ----------
const LAST={};
async function aiSummarizeLayer(kind,title,facts,question){
 const model=$('aiModel').value;$('aiCard').scrollIntoView({behavior:'smooth',block:'start'});
 if(!model){aiOut.textContent='Yerel model seçili değil. Ollama açıksa “Yerel modelleri bul” düğmesine bas ve bir model seç.';return}
 if(!facts||!facts.length){aiOut.textContent='Özetlenecek kayıt yok: önce ilgili katmanı yükle.';return}
 aiOut.textContent=`🧠 ${title}: ${facts.length} kayıt yerel modele (${model}) kanıt olarak veriliyor…`;
 try{const j=await postJSON('/api/ai-summarize',{model,kind,title,facts:facts.slice(0,150),question:question||''});
  aiOut.textContent=(j.verified?'✔ Doğrulanmış AI özeti':'✖ Özet doğrulanamadı')+` · ${title} · ${j.facts} kayıt · model ${j.model}\n\n`+(j.summary||j.rejected)+`\n\n${j.notice}`+(j.verified?'':'\n\nKayıtların kendisi geçerlidir; yalnız model özeti reddedildi.')}
 catch(e){aiOut.textContent='AI özeti alınamadı: '+e.message}}
function aiBtn(afterId,id,label){const b=document.createElement('button');b.id=id;b.className='mini';b.textContent=label||'🧠 AI özet';const ref=$(afterId);ref.parentNode.insertBefore(b,ref.nextSibling);return b}
aiBtn('eqStatus','eqAI').onclick=()=>aiSummarizeLayer('earthquakes',`${$('eqSrc').selectedOptions[0].text} depremleri (${$('eqHours').selectedOptions[0].text}, ${$('eqMin').value}+)`,(LAST.eq||[]).map(q=>`M${q.mag} ${q.magType} · ${q.place} · ${q.time} UTC · derinlik ${q.depthKm} km`));
aiBtn('gdeltStatus','gdeltAI').onclick=()=>aiSummarizeLayer('gdelt','GDELT otomatik olay kayıtları (görünen alan)',(LAST.gdelt||[]).map(e=>`${e.category} · ${e.place} · aktörler ${e.actor1||'-'} / ${e.actor2||'-'} · bahsedilme ${e.mentions} · ton ${e.tone} · ${e.added}`),'Bu otomatik olay kayıtlarındaki ana eğilimleri Türkçe özetle (hangi tür olaylar, nerede yoğun). Kayıtların doğrulanmamış otomatik çıkarım olduğunu belirt.');
aiBtn('gdacsStatus','gdacsAI').onclick=()=>aiSummarizeLayer('gdacs','GDACS afet uyarıları',(LAST.gdacs||[]).map(g=>`${g.typeTR} · ${g.alertTR} uyarı · ${g.name} · ${g.country||''} · ${g.severity||''} · ${g.from}`));
aiBtn('firmsStatus','firmsAI').onclick=()=>aiSummarizeLayer('fires','NASA FIRMS ısıl anomaliler',(LAST.fires||[]).map(f=>`${f.lat.toFixed(3)}, ${f.lon.toFixed(3)} · ${f.time} · güven ${f.confidence} · FRP ${f.frp} MW · ${f.daynight==='N'?'gece':'gündüz'}`));
aiBtn('osmStatus','osmAI').onclick=()=>aiSummarizeLayer('osm','OSM son değişiklikler',(LAST.osm||[]).map(c=>`${c.kind} · ${c.isNew?'yeni':'değişen'} · ${c.name||c.detail} · ${c.timestamp}`));
aiBtn('gpsJamStatus','gpsAI').onclick=()=>aiSummarizeLayer('gps','GPS doğruluk göstergesi (son 30 dk)',OC.gpsGrid(acSamples,Number($('gpsCell').value)).filter(c=>c.level!=='yetersiz').map(c=>`hücre ${c.s}–${c.n} K, ${c.w}–${c.e} D · uçak ${c.total} · düşük doğruluk ${c.bad} · seviye ${c.level}`),'Bu hücrelerde GPS karıştırma göstergesini Türkçe özetle; bunun kesin kanıt olmadığını, karıştırma/aldatma/arıza ayrımı yapılamadığını belirt.');
aiBtn('caseStatus','caseAI').onclick=()=>{const c=curCase();if(!c){state('caseStatus','Önce vaka seç.',true);return}aiSummarizeLayer('case','Vaka: '+c.name,c.items.map(i=>`${i.at} · ${i.type} · ${i.title}${i.note?' · '+i.note.slice(0,200):''}${Number.isFinite(i.lat)?' · '+i.lat.toFixed(4)+', '+i.lon.toFixed(4):''}${i.source?' · kaynak '+i.source:''}`),'Bu vaka kayıtlarından kronolojik, kaynaklı bir Türkçe durum özeti çıkar; doğrulanmamış veya eksik noktaları ayrıca belirt.')};
aiBtn('routeSafetyResult','safetyAI').onclick=()=>aiSummarizeLayer('safety','Seçili rota: OSM hız sınırı ve sabit denetim kayıtları',safetyState?[...safetyState.records.values()].sort((a,b)=>a.km-b.km).map(x=>x.kind==='fixed_camera'?`km ${x.km.toFixed(1)} · ${x.enforcement==='average_speed'?'ortalama hız koridoru':'sabit kamera'}${x.maxspeed?' · sınır '+x.maxspeed:''}`:`km ${x.km.toFixed(1)} · ${x.name||x.ref||x.highway} · hız sınırı ${x.maxspeed||x.maxspeedForward||'?'}`):[]);
aiBtn('routeTrafficResult','trafficAI').onclick=()=>aiSummarizeLayer('traffic','Seçili rota: TomTom örnek kesit ölçümleri',(trafficEntries||[]).map(t=>`km ${t.km.toFixed(1)} · ${t.road} · ${t.level.label} · ölçülen ${t.f.currentSpeed} km/sa · serbest ${t.f.freeFlowSpeed} km/sa · ${t.at}`));
aiBtn('incidentResult','incidentAI').onclick=()=>aiSummarizeLayer('incidents','Seçili rota: TomTom trafik olayları',(routeIncState?.list||[]).map(x=>`km ${x.km.toFixed(1)} · ${x.label} · ${x.description||''} · ${x.from||''} → ${x.to||''} · gecikme ${x.magnitude}${x.delaySec?' +'+Math.round(x.delaySec/60)+' dk':''}`),'Bu rotadaki trafik olaylarını sürücü için Türkçe özetle: kapanışlar ve gecikmeler hangi km\'de; resmî duyuru olmadığını belirt.');
// Katman yüklemelerinin son verisini sakla (fetch sonuçlarını sarmalayarak)
const v61api=apiJSON;apiJSON=async function(path,opt){const j=await v61api(path,opt);try{if(path.startsWith('/api/eq-tr'))LAST.eq=j.quakes;else if(path.startsWith('/api/gdelt-events'))LAST.gdelt=j.events;else if(path.startsWith('/api/gdacs'))LAST.gdacs=j.events;else if(path.startsWith('/api/firms'))LAST.fires=j.fires;else if(path.startsWith('/api/osm-changes'))LAST.osm=j.changes}catch{}return j};
// Ollama açıksa modelleri sessizce bul ve ilkini seç (her AI düğmesi hemen çalışsın)
(async()=>{try{if($('aiModel').value)return;const r=await fetch('/api/ollama-models');if(!r.ok)return;const j=await r.json();const ms=j.models||[];if(!ms.length)return;$('aiModel').replaceChildren(...ms.map(m=>new Option(m.name,m.name)));aiOut.textContent=`Yerel model hazır: ${ms[0].name} (${ms.length} model bulundu). Soru sorabilir veya katmanlardaki “🧠 AI özet” düğmelerini kullanabilirsin.`}catch{}})();
// Örnek sorular
{const s=document.createElement('select');s.id='aiExamples';s.style.marginTop='6px';s.add(new Option('Örnek soru seç…',''));for(const q of ['Gaziantep ile Kilis arası alternatif yollar','Kilis çevresinde son depremler','Kilis\'te hava durumu','Gaziantep nüfusu 5 km','Kilis uydu görüntüsü tarihi','Gaziantep trafik durumu','Hatay çevresinde yangın','Son afet uyarıları'])s.add(new Option(q,q));s.onchange=()=>{if(s.value){$('aiInput').value=s.value}};$('aiInput').parentNode.insertBefore(s,$('aiInput'))}

// ---------- v6.2: Baz istasyonları — OSM haberleşme yapıları (görünen alan) + OpenCellID ----------
const OP_COLOR={1:'#ffd200',2:'#e60000',3:'#00a3e0'};const opColor=m=>OP_COLOR[m]||'#9aa7b4';
let towerList=[],towerMeta=null,towerBusy2=false;
function clusterIcon(n,col){const s=n>=100?38:n>=20?32:26;return L.divIcon({className:'',iconSize:[s,s],iconAnchor:[s/2,s/2],html:`<div class="clusterIcon" style="width:${s}px;height:${s}px;line-height:${s-4}px;border-color:${col}">${n}</div>`})}
function drawTowers(){if(!map)return;layers.towers.clearLayers();if(!$('towers').checked)return;
 const groups=OC.gridCluster(towerList,t=>map.latLngToContainerPoint([t.lat,t.lon]),56);
 for(const g of groups){if(g.items.length>1&&map.getZoom()<15){L.marker([g.lat,g.lon],{icon:clusterIcon(g.items.length,'#c591fc')}).bindTooltip(g.items.length+' haberleşme yapısı (yakınlaştır)').on('click',()=>map.setView([g.lat,g.lon],Math.min(18,map.getZoom()+2))).addTo(layers.towers);continue}
  for(const t of g.items){const html=`<b>${esc(t.kind)}</b>${t.name?' · '+esc(t.name):''}<br>İşletmeci: ${esc(t.operator||'kayıtsız')}${t.height?' · yükseklik '+esc(t.height)+' m':''}<br>Hizmet: ${esc(t.services.join(', ')||'belirtilmemiş')}<br>OSM son düzenleme: ${t.lastEdit?displayTime(t.lastEdit):'—'} · <a target="_blank" rel="noopener" href="${goodURL(t.url)}">OSM kaydı</a><br><small>OSM kaydıdır; canlı sinyal veya cihaz bilgisi değildir.${t.certain?'':' Türü OSM\'de belirtilmemiş: haberleşme direği olduğu kesin değil.'}</small>`+tpopHTML(t.lat,t.lon,t.kind+(t.operator?' · '+t.operator:''))+caseBtn({title:'OSM '+t.kind+(t.operator?' · '+t.operator:''),lat:t.lat,lon:t.lon,url:t.url,source:'OpenStreetMap'});
   L.circleMarker([t.lat,t.lon],{radius:t.certain?6:5,color:'#2a1240',weight:1,fillColor:t.certain?'#c591fc':'#8a7a9e',fillOpacity:.9,dashArray:t.certain?null:'2 2'}).bindTooltip(t.kind).bindPopup(html).addTo(layers.towers)}}}
towerData=async function(){if(!map||!$('towers').checked||towerBusy2)return;const b=viewBounds();if(b.north-b.south>1.5||b.east-b.west>1.5){state('geoStatus','Görünen alan 1,5°×1,5°\'den büyük: haberleşme yapıları için yakınlaştır (yaklaşık il ölçeği).',true);return}
 towerBusy2=true;state('geoStatus','Görünen alandaki OSM haberleşme yapıları sorgulanıyor… (il ölçeğinde Overpass 1–3 dakika sürebilir; sonuç 6 saat önbellekte ve diskte)');
 try{const {data}=await jsonFetch('/api/towers?'+bq(b),200000);towerList=data.towers||[];towerMeta=data;drawTowers();const cert=towerList.filter(t=>t.certain).length;
  state('geoStatus',`${towerList.length} OSM haberleşme yapısı (kesin ${cert}, türü belirsiz direk ${towerList.length-cert}) · ${data.excluded} haberleşme dışı kule (gözetleme, minare, aydınlatma…) çıkarıldı · ${data.cached?'önbellek':data.server} ${displayTime(data.fetched)}${data.stale?' · ⚠ ESKİ önbellek':''}\nOSM baz istasyonlarının yalnız bir kısmını içerir; daha geniş kapsam için “📡 Baz istasyonları (OpenCellID)”.`)}
 catch(e){state('geoStatus','OSM haberleşme yapıları alınamadı: '+e.message,true)}finally{towerBusy2=false}};
if(map)map.on('zoomend',()=>{if($('towers').checked&&towerList.length)drawTowers()});

// OpenCellID
let ocidData=null,ocidRange=null,ocidAttr=false,ocidBusy=false;
async function ocidRefreshStatus(){try{const j=await apiJSON('/api/opencellid/status');const m=j.meta;
 state('ocidKeyStatus',j.keySaved?'OpenCellID anahtarı DPAPI ile kayıtlı.':'Anahtar yok. opencellid.org\'da ücretsiz hesap aç, “API access token”ı buraya kaydet.');
 state('ocidStatus',j.imported?`Yerel hücre dizini: ${m.rows.toLocaleString('tr-TR')} hücre (MCC ${m.mcc}) · içe aktarma ${fmtTR(m.importedAt)} · gözlem aralığı ${m.oldestSeen||'—'} → ${m.newestSeen||'—'} · ${m.source}`:'Henüz hücre verisi yok. Anahtarla “Türkiye dosyasını indir” veya siteden indirdiğin 286.csv.gz dosyasını içe aktar.',!j.imported)}catch(e){state('ocidStatus','Durum okunamadı: '+e.message,true)}}
$('ocidKeySave').onclick=async()=>{try{await postJSON('/api/keys?name=opencellid',{key:$('ocidKey').value.trim()});$('ocidKey').value='';ocidRefreshStatus()}catch(e){state('ocidKeyStatus','Kaydedilemedi: '+e.message,true)}};
$('ocidKeyDel').onclick=async()=>{if(!confirm('Kayıtlı OpenCellID anahtarı silinsin mi? (İndirilmiş hücre verisi kalır)'))return;try{await apiJSON('/api/keys?name=opencellid',{method:'DELETE'});ocidRefreshStatus()}catch(e){state('ocidKeyStatus','Silinemedi',true)}};
$('ocidDownload').onclick=async()=>{if(!confirm('OpenCellID Türkiye (MCC 286) dosyası indirilecek ve bu bilgisayarda dizinlenecek.\n\n• Dosya onlarca MB olabilir; birkaç dakika sürebilir.\n• OpenCellID indirme sayısını sınırlar; sınır aşılırsa hata mesajı aynen gösterilir.\n• Veri CC BY-SA 4.0 lisanslıdır; haritada “© OpenCelliD” gösterilir.\n\nDevam edilsin mi?'))return;
 const btn=$('ocidDownload');btn.disabled=true;state('ocidStatus','İndiriliyor ve dizinleniyor… (pencereyi kapatma)');try{const j=await postJSON('/api/opencellid/download',{});state('ocidStatus',`✔ ${j.meta.rows.toLocaleString('tr-TR')} hücre içe aktarıldı.`);await ocidRefreshStatus();if($('ocidOn').checked)ocidLoad()}catch(e){state('ocidStatus',e.message,true)}finally{btn.disabled=false}};
$('ocidFile').onchange=async e=>{const f=e.target.files[0];if(!f)return;if(f.size>900e6){state('ocidStatus','Dosya 900 MB\'tan büyük; ülke dosyasını (286.csv.gz) kullan.',true);return}
 state('ocidStatus',`${f.name} (${(f.size/1048576).toFixed(1)} MB) içe aktarılıyor…`);try{const r=await fetch('/api/opencellid/import-file?name='+encodeURIComponent(f.name),{method:'POST',headers:{'Content-Type':/\.gz$/i.test(f.name)?'application/gzip':'text/csv'},body:f});if(!r.ok)throw Error((await r.text()).slice(0,240));const j=await r.json();state('ocidStatus',`✔ ${j.meta.rows.toLocaleString('tr-TR')} hücre içe aktarıldı (${j.meta.skipped} satır atlandı).`);await ocidRefreshStatus();if($('ocidOn').checked)ocidLoad()}catch(err){state('ocidStatus','İçe aktarılamadı: '+err.message,true)}finally{e.target.value=''}};
async function ocidLoad(){if(!map||!$('ocidOn').checked||ocidBusy)return;const b=viewBounds();if(b.north-b.south>3||b.east-b.west>3){state('ocidStats','Görünen alan 3°×3°\'ten büyük: yakınlaştır.',true);return}
 ocidBusy=true;try{const j=await apiJSON(`/api/opencellid/cells?${bq(b)}&mode=${$('ocidMode').value}&radio=${$('ocidRadio').value}&mnc=${$('ocidMnc').value}`);ocidData=j;OL.cells.clearLayers();
  if(!ocidAttr){map.attributionControl.addAttribution('Hücre verisi © <a href="https://opencellid.org" target="_blank" rel="noopener">OpenCelliD</a> CC BY-SA 4.0');ocidAttr=true}
  if(j.clusters)for(const c of j.clusters)L.marker([c.lat,c.lon],{icon:clusterIcon(c.count,'#4ecbf2')}).bindTooltip(c.count+' kayıt (yakınlaştır)').on('click',()=>map.setView([c.lat,c.lon],Math.min(18,map.getZoom()+2))).addTo(OL.cells);
  for(const c of j.items){const site=c.count>0;const html=`<b>${esc(c.radio)}</b> · ${esc(c.operator)}<br>${site?`eNB ${c.enb} · ${c.count} hücre (sektör/frekans)`:`${/^(LTE|NR)/.test(c.radio)?'TAC':'LAC'} ${c.area} · Cell ID ${c.cell}${c.enb?' · eNB '+c.enb:''}`}<br>Ölçüm yayılımı ~${c.rangeM.toLocaleString('tr-TR')} m · ${c.samples.toLocaleString('tr-TR')} ölçüm · son görülme ${esc(c.updated)}<br><small>Konum ölçümlerden tahmin edilir; anten yeri değildir. Bağlı cihaz/abone bilgisi yoktur. © OpenCelliD CC BY-SA 4.0</small><br><button class="mini" onclick="ocidShowRange(${c.lat},${c.lon},${c.rangeM})">Ölçüm yayılımını göster</button><button class="mini" onclick="towerPopulation(${c.lat},${c.lon})">👥 Çevre nüfusu</button>`+caseBtn({title:`OpenCellID ${c.radio} · ${c.operator}${site?' · eNB '+c.enb:' · Cell '+c.cell}`,lat:c.lat,lon:c.lon,source:'OpenCelliD (CC BY-SA 4.0)',note:`Son görülme ${c.updated} · ${c.samples} ölçüm · yayılım ${c.rangeM} m`});
   L.circleMarker([c.lat,c.lon],{radius:site?7:c.radio.startsWith('NR')?6:c.radio.startsWith('LTE')?5:4,color:'#0b1e32',weight:1,fillColor:opColor(c.mnc),fillOpacity:.85}).bindTooltip(`${c.operator} · ${c.radio}`).bindPopup(html).addTo(OL.cells)}
  const br=Object.entries(j.byRadio).map(([k,v])=>k+' '+v.toLocaleString('tr-TR')).join(' · '),bo=Object.entries(j.byOperator).map(([k,v])=>k+' '+v.toLocaleString('tr-TR')).join(' · ');
  state('ocidStats',`Görünen alanda ${j.total.toLocaleString('tr-TR')} hücre${j.sites!=null?` → ${j.sites.toLocaleString('tr-TR')} tahmini LTE site (eNB)`:''}${j.clusters?' (çok kayıt: gruplanmış gösterim)':''}\n${br}\n${bo}\n${j.notice}`)}
 catch(e){OL.cells.clearLayers();state('ocidStats',e.message,true)}finally{ocidBusy=false}}
window.ocidShowRange=(lat,lon,r)=>{if(ocidRange)map.removeLayer(ocidRange);ocidRange=L.circle([lat,lon],{radius:Math.max(50,r),color:'#4ecbf2',weight:1,dashArray:'5 5',fillOpacity:.05}).bindTooltip('Ölçüm yayılımı (kapsama alanı değildir)').addTo(map)};
for(const id of ['ocidOn','ocidMode','ocidRadio','ocidMnc'])$(id).onchange=()=>{if($('ocidOn').checked)ocidLoad();else{OL.cells.clearLayers();if(ocidRange){map.removeLayer(ocidRange);ocidRange=null}state('ocidStats','Katman kapalı.')}};
let ocidTimer;if(map)map.on('moveend',()=>{clearTimeout(ocidTimer);ocidTimer=setTimeout(()=>{if($('ocidOn').checked)ocidLoad()},700)});
aiBtn('ocidStats','ocidAI').onclick=()=>{const d=ocidData;if(!d){aiOut.textContent='Önce OpenCellID katmanını aç.';return}aiSummarizeLayer('towers','OpenCellID hücre istatistiği (görünen alan)',[`Toplam hücre: ${d.total}`,...(d.sites!=null?[`Tahmini LTE site (eNB): ${d.sites}`]:[]),...Object.entries(d.byRadio).map(([k,v])=>`Teknoloji ${k}: ${v}`),...Object.entries(d.byOperator).map(([k,v])=>`Operatör ${k}: ${v}`)],'Bu alandaki hücre dağılımını operatör ve teknolojiye göre Türkçe özetle; konumların tahmini olduğunu ve abone/cihaz bilgisi içermediğini belirt.')};
ocidRefreshStatus();

// ---------- v6.3: Haberleşme yapısı taraması — çizilen alan veya şehir/ilçe idari sınırı ----------
OL.twscan=map?L.layerGroup().addTo(map):null;
let twResult=null,twCands=[],twBusy=false;
function towerMarker(t){const html=`<b>${esc(t.kind)}</b>${t.name?' · '+esc(t.name):''}<br>İşletmeci: ${esc(t.operator||'kayıtsız')}${t.height?' · yükseklik '+esc(t.height)+' m':''}<br>Hizmet: ${esc((t.services||[]).join(', ')||'belirtilmemiş')}<br>OSM son düzenleme: ${t.lastEdit?displayTime(t.lastEdit):'—'} · <a target="_blank" rel="noopener" href="${goodURL(t.url)}">OSM kaydı</a><br><small>OSM kaydıdır; canlı sinyal veya cihaz bilgisi değildir.${t.certain?'':' Türü OSM\'de belirtilmemiş.'}</small>`+tpopHTML(t.lat,t.lon,t.kind+(t.operator?' · '+t.operator:''))+caseBtn({title:'OSM '+t.kind+(t.operator?' · '+t.operator:''),lat:t.lat,lon:t.lon,url:t.url,source:'OpenStreetMap'});
 return L.circleMarker([t.lat,t.lon],{radius:t.certain?7:5,color:'#2a1240',weight:2,fillColor:t.certain?'#e07bff':'#8a7a9e',fillOpacity:.95,dashArray:t.certain?null:'2 2'}).bindTooltip(t.kind+(t.operator?' · '+t.operator:'')).bindPopup(html)}
function twCount(arr,key){const m={};for(const x of arr){const k=key(x)||'kayıtsız';m[k]=(m[k]||0)+1}return Object.entries(m).sort((a,b)=>b[1]-a[1])}
async function twOcid(bbox,geom){try{const st=await apiJSON('/api/opencellid/status');if(!st.imported)return 'OpenCellID: veri içe aktarılmamış (📡 Baz istasyonları bölümü).';
  if(bbox.north-bbox.south>3||bbox.east-bbox.west>3)return 'OpenCellID: alan 3°\'ten büyük, sayılmadı.';
  // kümeleme olmadan tüm kayıtlar için operatör/teknoloji filtresiz sorgu; 3000+ ise yalnız toplam sayılar sunucudan gelir
  const j=await apiJSON(`/api/opencellid/cells?${bq(bbox)}&mode=cells`);let items=j.items||[];
  if(geom&&items.length)items=items.filter(c=>OC.pointInGeoJSON(c.lat,c.lon,geom));
  if(j.clusters)return `OpenCellID: kutu içinde ${j.total.toLocaleString('tr-TR')} hücre (çok kayıt: sınır içi süzme için alanı daralt) · ${Object.entries(j.byOperator).map(([k,v])=>k+' '+v).join(' · ')}`;
  const sites=new Set(items.filter(c=>c.enb).map(c=>c.mnc+':'+c.enb)).size;
  return `OpenCellID (sınır içi): ${items.length.toLocaleString('tr-TR')} hücre · tahmini LTE site ${sites} · ${twCount(items,c=>c.operator).map(([k,v])=>k+' '+v).join(' · ')} · ${twCount(items,c=>c.radio).map(([k,v])=>k+' '+v).join(' · ')}`}catch(e){return 'OpenCellID sayımı yapılamadı: '+e.message}}
async function twRun(label,url,bbox,geom){if(twBusy)return;twBusy=true;OL.twscan.eachLayer(l=>{if(!l._twOutline)OL.twscan.removeLayer(l)});state('twStatus',`${label}: OSM haberleşme yapıları taranıyor… (Overpass il ölçeğinde 1–3 dk sürebilir; sonuç 6 saat önbellekte)`);$('twList').replaceChildren();
 try{const {data}=await jsonFetch(url,200000);const list=data.towers||[];twResult={label,list,fetched:data.fetched,scope:data.scope};
  const groups=OC.gridCluster(list,t=>map.latLngToContainerPoint([t.lat,t.lon]),40);for(const t of list)OL.twscan.addLayer(towerMarker(t));
  const cert=list.filter(t=>t.certain).length;const ocid=await twOcid(bbox,geom);
  state('twStatus',`${label}: ${list.length} OSM haberleşme yapısı (kesin ${cert}, türü belirsiz ${list.length-cert}) · ${data.excluded} haberleşme dışı kule çıkarıldı · ${data.cached?'önbellek':data.server} ${displayTime(data.fetched)}${data.stale?' · ⚠ ESKİ önbellek':''}`);
  state('twSummary',`Tür: ${twCount(list,t=>t.kind).map(([k,v])=>v+' × '+k).join(' · ')||'—'}\nİşletmeci: ${twCount(list,t=>t.operator).slice(0,6).map(([k,v])=>k+' '+v).join(' · ')||'—'}\nHizmet: ${twCount(list.flatMap(t=>t.services.length?t.services:['belirtilmemiş']),s=>s).map(([k,v])=>k+' '+v).join(' · ')}\n${ocid}\nNot: OSM gönüllü haritalamadır; baz istasyonlarının yalnız bir kısmı kayıtlıdır.`);
  for(const t of list.slice(0,300)){const b=document.createElement('button');b.className='alertRow';b.style.borderLeftColor=t.certain?'#e07bff':'#8a7a9e';b.textContent=`${t.kind}${t.operator?' · '+t.operator:''}${t.height?' · '+t.height+' m':''} · ${t.lat.toFixed(4)}, ${t.lon.toFixed(4)}`;b.onclick=()=>{ensure2D();map.setView([t.lat,t.lon],Math.max(15,map.getZoom()))};$('twList').append(b)}
  if(list.length&&!geom)map.fitBounds(L.latLngBounds(list.map(t=>[t.lat,t.lon])).pad(0.1));
 }catch(e){state('twStatus',`${label}: tarama tamamlanamadı — ${e.message}. Daha küçük bir alan seç veya sonra yeniden dene (⚙ OSM sorgu sunucusu kartından başka sunucu eklenebilir).`,true)}finally{twBusy=false}}
$('twRect').onclick=()=>{ensure2D();pickPoint('twStatus','Alanın İLK köşesine tıkla',p1=>{const m1=L.circleMarker(p1,{radius:4,color:'#e07bff'}).addTo(OL.twscan);pickPoint('twStatus','Alanın KARŞI köşesine tıkla',p2=>{OL.twscan.removeLayer(m1);
 const b={south:Math.min(p1[0],p2[0]),north:Math.max(p1[0],p2[0]),west:Math.min(p1[1],p2[1]),east:Math.max(p1[1],p2[1])};
 if(b.north-b.south>1.5||b.east-b.west>1.5){state('twStatus','Seçilen alan 1,5°×1,5°\'ten büyük. Daha küçük alan seç ya da şehir/ilçe adıyla tara.',true);return}
 if(b.north-b.south<0.001||b.east-b.west<0.001){state('twStatus','Alan çok küçük; iki farklı köşe seç.',true);return}
 OL.twscan.clearLayers();const r=L.rectangle([[b.south,b.west],[b.north,b.east]],{color:'#e07bff',weight:2,dashArray:'6 5',fill:false});r._twOutline=true;r.addTo(OL.twscan);
 const km=OC.polygonArea([[b.south,b.west],[b.south,b.east],[b.north,b.east],[b.north,b.west]])/1e6;twRun(`Seçilen alan (≈${km.toLocaleString('tr-TR',{maximumFractionDigits:0})} km²)`,'/api/towers?'+bq(b),b,null)})})};
$('twCityFind').onclick=async()=>{const q=$('twCity').value.trim();if(q.length<2){state('twStatus','Şehir/ilçe adı yaz.',true);return}state('twStatus','“'+q+'” idari sınırı aranıyor…');
 try{const {data}=await jsonFetch('/api/location-search?q='+encodeURIComponent(q)+'&center=0&tr=1',30000);twCands=(data.candidates||[]).filter(c=>c.osmType==='relation'&&(c.kind==='admin_area'||c.kind==='settlement_boundary'));
  const s=$('twCityChoices');s.replaceChildren();if(!twCands.length){s.add(new Option('İdari sınır bulunamadı',''));state('twStatus','Bu adla OSM idari sınırı (il/ilçe/belde) bulunamadı. Tam ad dene (ör. “Kilis”, “Kadirli”, “Şahinbey”).',true);return}
  twCands.forEach((c,i)=>s.add(new Option(`${c.kindLabel.replace(' (idari alan)','')} · ${c.displayName}`,String(i))));state('twStatus',`${twCands.length} idari sınır bulundu. Doğrusunu seçip “Sınır içini tara”ya bas.`)}catch(e){state('twStatus','Arama başarısız: '+e.message,true)}};
$('twCity').addEventListener('keydown',e=>{if(e.key==='Enter'){e.preventDefault();$('twCityFind').click()}});
$('twCityScan').onclick=async()=>{const c=twCands[Number($('twCityChoices').value)];if(!c){state('twStatus','Önce şehir/ilçe ara ve listeden seç.',true);return}ensure2D();OL.twscan.clearLayers();state('twStatus','Sınır çizgisi alınıyor…');
 let geom=null,bbox=null;try{const {data}=await jsonFetch('/api/boundary?rel='+c.osmId,40000);geom=data.geojson;const g=L.geoJSON(geom,{style:{color:'#e07bff',weight:2,dashArray:'6 5',fill:false},interactive:false});g._twOutline=true;g.addTo(OL.twscan);const lb=g.getBounds();map.fitBounds(lb.pad(0.05));bbox={south:lb.getSouth(),west:lb.getWest(),north:lb.getNorth(),east:lb.getEast()}}
 catch(e){state('twStatus','Sınır çizgisi alınamadı ('+e.message+'); tarama yine sınır içinde yapılacak.',true)}
 await twRun(`${c.label} (${c.kindLabel.replace(' (idari alan)','')})`,'/api/towers?rel='+c.osmId,bbox||viewBounds(),geom)};
$('twClear').onclick=()=>{OL.twscan.clearLayers();twResult=null;$('twList').replaceChildren();state('twStatus','Temizlendi.');state('twSummary','')};
$('twCsv').onclick=()=>{if(!twResult||!twResult.list.length){state('twStatus','Önce tarama yap.',true);return}const q=v=>'"'+String(v??'').replace(/"/g,'""')+'"';
 const rows=['id,tur,kesin,isletmeci,yukseklik_m,hizmet,enlem,boylam,son_duzenleme,osm_baglanti',...twResult.list.map(t=>[t.id,t.kind,t.certain?'evet':'hayır',t.operator,t.height,(t.services||[]).join(' '),t.lat,t.lon,t.lastEdit,t.url].map(q).join(','))];
 download('haberlesme-yapilari-'+safeName(twResult.label)+'.csv','﻿'+rows.join('\r\n'),'text/csv;charset=utf-8')};
aiBtn('twSummary','twAI').onclick=()=>{if(!twResult){aiOut.textContent='Önce tarama yap.';return}aiSummarizeLayer('towers','Haberleşme yapısı taraması: '+twResult.label,$('twSummary').textContent.split('\n').filter(Boolean).concat(twResult.list.slice(0,60).map(t=>`${t.kind} · ${t.operator||'işletmeci kayıtsız'} · ${t.lat.toFixed(3)}, ${t.lon.toFixed(3)}`)),'Bu alandaki haberleşme yapılarını tür, işletmeci ve dağılım açısından Türkçe özetle; OSM kapsamının eksik olduğunu belirt.')};

// ---------- v6.3: Kararlılık — istemci hataları, bildirim, sistem durumu ----------
const clientErrors=[];
function toast(msg,bad=true){let t=$('atlasToast');if(!t){t=document.createElement('div');t.id='atlasToast';document.body.append(t)}t.textContent=msg;t.className=bad?'show bad':'show';clearTimeout(t._h);t._h=setTimeout(()=>t.className='',7000)}
function noteClientError(where,msg){const line=new Date().toLocaleTimeString('tr-TR')+' · '+where+': '+String(msg).slice(0,240);clientErrors.push(line);if(clientErrors.length>30)clientErrors.shift();toast('⚠ '+line+' (Sistem durumu panelinde kayıtlı)')}
window.addEventListener('error',e=>{if(e&&e.message&&!/ResizeObserver/.test(e.message))noteClientError('Arayüz hatası',e.message+(e.lineno?' (satır '+e.lineno+')':''))});
window.addEventListener('unhandledrejection',e=>{const m=e&&e.reason&&(e.reason.message||String(e.reason));if(m&&!/AbortError|aborted/i.test(m))noteClientError('İşlenmemiş hata',m)});
async function loadDiag(){try{const d=await apiJSON('/api/diag');const tle=Object.entries(d.tle||{}).filter(([k])=>k!=='celestrakPausedUntil').map(([g,v])=>`${g}: ${v.count} uydu · ${v.source} · ${fmtTR(v.fetched)}`).join('\n')||'henüz yok';
 state('diagOut',`Sürüm ${d.version} · çalışma süresi ${d.uptime} · bellek ${d.memAllocMB} MB (sistem ${d.memSysMB} MB) · iş parçacığı ${d.goroutines}
Bellek önbelleği: ${d.memCache.entries} kayıt · ${d.memCache.mb}/${d.memCache.limitMB} MB · trafik karosu ${d.trafficTiles}
Overpass disk önbelleği: ${d.overpassDiskCache.files} kayıt · ${(d.overpassDiskCache.bytes/1048576).toFixed(1)} MB · sunucu sırası: ${d.overpassServers.map(u=>u.replace(/^https?:\/\//,'').replace('/api/interpreter','')).join(' → ')}
Uydu TLE (disk):\n${tle}${d.tle&&d.tle.celestrakPausedUntil?'\n⚠ CelesTrak duraklatıldı: '+fmtTR(d.tle.celestrakPausedUntil):''}
OpenCellID: ${d.opencellid.cells.toLocaleString('tr-TR')} hücre
Veri klasörü: ${d.dataDir}\nGünlük dosyası: ${d.logFile}
Sunucudaki son uyarılar:\n${d.recentErrors.length?d.recentErrors.slice(-8).join('\n'):'yok'}
Arayüz hataları (bu oturum):\n${clientErrors.length?clientErrors.slice(-8).join('\n'):'yok'}`)}catch(e){state('diagOut','Sistem durumu okunamadı: '+e.message,true)}}
$('diagRefresh').onclick=loadDiag;$('dDiag').addEventListener('toggle',()=>{if($('dDiag').open)loadDiag()});
// Sekme görünmezken arka plan sorgularını azalt; görünür olunca hemen tazele
document.addEventListener('visibilitychange',()=>{if(!document.hidden){if($('planes').checked)flights();if($('satellites').checked)drawSats()}});

// ---------- Başlangıç ----------
keyStatus();wbInit();loadCases();
