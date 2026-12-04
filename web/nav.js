// OSINT Atlas TR v6 — Navigasyon, rota, güzergâh güvenliği, TomTom kesitleri ve AI yönlendirici bağlamaları.
// index.html içindeki ortak yardımcıları ($, state, jsonFetch, esc, goodURL, displayTime, map, chooseMode...) kullanır.
'use strict';
const NC=NavCore;
const kmTR=v=>Number(v).toLocaleString('tr-TR',{minimumFractionDigits:1,maximumFractionDigits:1});
let atlasRouteLayer=null,atlasRouteData=[],selectedRouteIndex=0,routeMeta=null,routeModel=null;
let routeWarningsLayer=null,trafficOverlay=null,trafficPointsLayer=null,trafficEntries=[],safetyState=null,safetyAbort=null;
let liveWatch=null,livePos=null,liveAcc=0,liveMarker=null,liveAccuracy=null,snapMarker=null,snapLine=null;
let navActive=false,navDestination=null,navVia=[],navOffCount=0,navLastReroute=0,navRerouting=false,navHint=undefined;
const candStore={};
const qualityText={verified:'✔ Doğrulanmış merkez',likely:'≈ Olası merkez',not_center:'⚠ MERKEZ DEĞİL'};
function routeMsg(msg,bad=false){state('routeStatus',msg,bad)}
function centerMode(){return $('routeCityCenter').checked&&!$('routeNeighborhood').checked}
function selPoint(id){try{const v=JSON.parse($(id).value||'null');return Array.isArray(v)&&v.length===2&&v.every(Number.isFinite)?v:null}catch{return null}}
async function errorText(r){const t=await r.text();try{const j=JSON.parse(t);return (j.error||t)+(j.kind?' ['+j.kind+']':'')}catch{return t.trim().slice(0,240)}}
function setSingleChoice(selectId,label,point){$(selectId).replaceChildren(new Option(label,JSON.stringify(point)));$(selectId).selectedIndex=0;candStore[selectId]=[];showChoiceInfo(selectId)}

// ---------- Bağlantı durumu (internet yokken dürüst durum) ----------
async function netCheck(){
 const el=$('netState');let local=false;
 try{const r=await fetch('/api/health',{cache:'no-store'});local=r.ok}catch{}
 if(!local){state('netState','Yerel Atlas sunucusuna ulaşılamıyor. Uygulama (EXE) kapanmış olabilir; yeniden başlatın.',true);$('server').textContent='● Sunucu yok';$('server').style.color='#ff9a9a';return}
 if(!navigator.onLine){state('netState','İnternet yok: harita karoları, rota, trafik ve OSM sorguları çalışmaz. Çizili rota ve adımlar görüntülenebilir; yeniden hesaplama yapılmaz.',true);$('server').textContent='● Çevrimdışı';$('server').style.color='#ffd282';return}
 state('netState','Yerel sunucu çalışıyor · tarayıcı çevrimiçi bildiriyor (dış servislerin erişimi ayrıca denetlenir).');$('server').textContent='● Yerel sunucu · v6.5-dev';$('server').style.color='';
}
window.addEventListener('online',netCheck);window.addEventListener('offline',netCheck);setInterval(netCheck,30000);netCheck();

// ---------- Yer arama ----------
async function locationOptions(query,selectId){
 if(query.trim().length<2){routeMsg('En az iki karakterlik yer adı yaz.',true);return}
 const pc=typeof OsintCore!=='undefined'&&OsintCore.parseCoord(query);
 if(pc){const lbl=(pc.mgrs?'MGRS '+pc.mgrs:'Koordinat')+' ('+pc.lat.toFixed(5)+', '+pc.lon.toFixed(5)+')';setSingleChoice(selectId,lbl,[pc.lat,pc.lon]);routeMsg(lbl+' doğrudan kullanıldı (yer araması yapılmadı).');return}
 routeMsg('“'+query.trim()+'” OpenStreetMap üzerinde aranıyor…');const sel=$(selectId);
 try{
  const {data}=await jsonFetch('/api/location-search?q='+encodeURIComponent(query.trim())+'&center='+(centerMode()?'1':'0')+'&tr='+($('routeTR').checked?'1':'0'));
  const list=Array.isArray(data.candidates)?data.candidates:[];candStore[selectId]=list;sel.replaceChildren();
  if(!list.length){sel.add(new Option('Yer bulunamadı',''));showChoiceInfo(selectId);routeMsg('Eşleşme bulunamadı. Daha ayrıntılı ad dene (ör. “Yeni Mahalle, Kadirli”) veya “Yalnız Türkiye” seçeneğini kapat.',true);return}
  sel.add(new Option('Lütfen doğru konumu seç ('+list.length+' sonuç)',''));
  for(const c of list){const q=centerMode()?(qualityText[c.centerQuality]||''):'';const o=new Option((q?q+' · ':'')+c.kindLabel+' · '+c.displayName,JSON.stringify([c.lat,c.lon]));o.title=c.note||'';sel.add(o)}
  const f=list[0];if((centerMode()&&f&&(f.centerQuality==='verified'||f.centerQuality==='likely'))||(!centerMode()&&list.length===1))sel.selectedIndex=1;
  showChoiceInfo(selectId);
  routeMsg(list.length+' sonuç listelendi'+(sel.selectedIndex>0?'; en uygun kayıt otomatik seçildi — doğruluğunu kontrol et.':'. Listeden seç.')+(data.notice?' ⚠ '+data.notice:''),!!data.notice);
 }catch(e){sel.replaceChildren(new Option('Arama başarısız',''));routeMsg('Yer araması başarısız: '+e.message,true)}
}
function showChoiceInfo(selectId){const info=$(selectId.replace('Choices','Info'));if(!info)return;const list=candStore[selectId]||[],c=list[$(selectId).selectedIndex-1];if(!c){info.textContent='';return}
 info.innerHTML=(c.centerQuality==='not_center'?'<span class="error">⚠ '+esc(c.note)+'</span>':esc(c.kindLabel)+(c.note?' · <span class="warn">'+esc(c.note)+'</span>':''))+' · <a class="footlink" target="_blank" rel="noopener" href="'+goodURL(c.osmUrl)+'">OSM kaydı</a>'}
for(const id of ['fromChoices','viaChoices','toChoices'])$(id).addEventListener('change',()=>showChoiceInfo(id));
const resetChoices=msg=>{for(const id of ['fromChoices','viaChoices','toChoices']){$(id).replaceChildren(new Option('Yeniden arama gerekli',''));candStore[id]=[];showChoiceInfo(id)}routeMsg(msg)};
$('routeNeighborhood').onchange=()=>resetChoices('Mahalle/adres ayarı değişti. Konumları tekrar ara.');
$('routeCityCenter').onchange=()=>resetChoices('Merkez ayarı değişti. Başlangıç ve varış yerlerini tekrar ara.');
$('findFrom').onclick=()=>locationOptions($('routeFrom').value,'fromChoices');
$('findVia').onclick=()=>locationOptions($('routeVia').value,'viaChoices');
$('findTo').onclick=()=>locationOptions($('routeTo').value,'toChoices');
$('clearVia').onclick=()=>{$('routeVia').value='';$('viaChoices').replaceChildren(new Option('Ara durak yok',''));candStore.viaChoices=[];showChoiceInfo('viaChoices')};
for(const [inp,sel] of [['routeFrom','fromChoices'],['routeVia','viaChoices'],['routeTo','toChoices']])$(inp).addEventListener('keydown',e=>{if(e.key==='Enter'){e.preventDefault();locationOptions($(inp).value,sel)}});

// ---------- Favoriler (yerel kayıtlı yerler) ----------
function fillFavorites(){const s=$('favChoices');if(!s)return;const cur=s.value;s.replaceChildren(new Option('Kayıtlı yerlerden seç…',''));for(const x of (savedPlaces||[]).slice().reverse().slice(0,80))s.add(new Option(x.name,JSON.stringify({n:x.name,p:[x.lat,x.lon]})));s.value=cur}
const v6ShowSaved=showSaved;showSaved=async function(){await v6ShowSaved();fillFavorites()};
function favPick(){try{return JSON.parse($('favChoices').value||'null')}catch{return null}}
$('favFrom').onclick=()=>{const f=favPick();if(!f)return routeMsg('Önce kayıtlı bir yer seç.',true);setSingleChoice('fromChoices','★ '+f.n,f.p);$('routeFrom').value=f.n;routeMsg('Başlangıç kayıtlı yere ayarlandı.')};
$('favTo').onclick=()=>{const f=favPick();if(!f)return routeMsg('Önce kayıtlı bir yer seç.',true);setSingleChoice('toChoices','★ '+f.n,f.p);$('routeTo').value=f.n;routeMsg('Varış kayıtlı yere ayarlandı.')};
fillFavorites();

// ---------- Rota hesaplama ----------
async function fetchRoutes(start,end,via){
 const r=await fetch('/api/road-routes',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({startLat:start[0],startLon:start[1],endLat:end[0],endLon:end[1],via:via&&via.length?via:undefined})});
 if(!r.ok)throw Error(await errorText(r));return r.json();
}
function applyRoutes(d,label){
 let routes=(Array.isArray(d.routes)?d.routes:[]).map((r,i)=>Object.assign(r,{_osrmIndex:i}));
 if(!routes.length)throw Error('Rota bulunamadı');
 const pref=$('routePref').value;routes.sort((a,b)=>pref==='shortest'?a.distance-b.distance:a.duration-b.duration);
 atlasRouteData=routes;routeMeta={fetched:d.fetched,source:d.source,validation:d.validation||{warnings:[],ok:true},notice:d.notice,label};
 const box=$('routeResults');box.replaceChildren();
 const v=routeMeta.validation;const vbox=$('routeValidation');vbox.replaceChildren();
 for(const wp of v.waypoints||[]){const p=document.createElement('div');p.className='sub';p.textContent=wp.label+': “'+(wp.road||'adsız yol')+'” yoluna '+wp.snapM+' m mesafeden eşlendi';vbox.append(p)}
 for(const w of v.warnings||[]){const p=document.createElement('div');p.className=v.ok?'warn':'error';p.textContent='⚠ '+w;vbox.append(p)}
 routes.forEach((r,i)=>{const el=document.createElement('button');el.style.cssText='width:100%;margin-top:7px;text-align:left';el.textContent=`${i+1}. güzergâh: ${(r.distance/1000).toLocaleString('tr-TR',{maximumFractionDigits:1})} km · ~${Math.round(r.duration/60)} dk (trafiksiz)${(r.legs||[]).map(l=>l.summary).filter(Boolean).length?' · '+(r.legs||[]).map(l=>l.summary).filter(Boolean).join(' / '):''}`;el.onclick=()=>drawRoutes(i);box.append(el)});
 const foot=document.createElement('p');foot.className='sub';foot.textContent='Kaynak: '+(d.source||'OSRM')+' · Sorgu: '+displayTime(d.fetched)+' · '+(d.notice||'')+(routes.length===1?' Bu sorguda tek güzergâh döndü; alternatif uydurulmaz.':'');box.append(foot);
 drawRoutes(0);
}
$('calculateRoutes').onclick=async()=>{
 navStop('Yeni rota hesaplanıyor.');
 const a=selPoint('fromChoices'),b=selPoint('toChoices'),via=selPoint('viaChoices');
 if(!a||!b){routeMsg('Önce başlangıç ve varış yerlerini arayıp listelerden seç.',true);return}
 routeMsg('Seçilen noktalar arasında gerçek yol ağı güzergâhı hesaplanıyor…');$('routeResults').replaceChildren();$('routeValidation').replaceChildren();
 try{const d=await fetchRoutes(a,b,via?[via]:[]);navDestination=b;navVia=via?[via]:[];applyRoutes(d);
  routeMsg(atlasRouteData.length+' güzergâh bulundu'+(via?' (ara duraklı; OSRM ara duraklı sorguda alternatif üretmez)':'')+'. Süreler canlı trafik içermez.'+(routeMeta.validation.ok?'':' ⚠ Doğrulama uyarılarını oku.'),!routeMeta.validation.ok);
  state('navSummary','Güzergâh hazır. Konum izlemeyi başlatıp “Navigasyonu başlat” seç.');
 }catch(e){atlasRouteData=[];routeModel=null;routeMsg('Rota hesaplanamadı: '+e.message,true)}
};
$('routePref').onchange=()=>{if(!atlasRouteData.length)return;const pref=$('routePref').value;const cur=atlasRouteData[selectedRouteIndex];atlasRouteData.sort((a,b)=>pref==='shortest'?a.distance-b.distance:a.duration-b.duration);applyRoutes({routes:atlasRouteData,fetched:routeMeta.fetched,source:routeMeta.source,validation:routeMeta.validation,notice:routeMeta.notice});drawRoutes(Math.max(0,atlasRouteData.indexOf(cur)))};
function clearRouteOverlays(){clearTrafficMap();if(routeWarningsLayer&&map)map.removeLayer(routeWarningsLayer);routeWarningsLayer=null;safetyState=null;$('safetyList').replaceChildren();$('routeSafetyRetry').hidden=true;if(typeof incidentLayer!=='undefined'&&incidentLayer&&map){map.removeLayer(incidentLayer);incidentLayer=null}if($('incidentList'))$('incidentList').replaceChildren();if(typeof routeIncState!=='undefined')routeIncState=null}
function drawRoutes(n=0){
 selectedRouteIndex=n;clearRouteOverlays();
 $('routeSafetyResult').textContent='Bu güzergâhın hız/kamera kayıtlarını sorgulamak için düğmeyi kullan.';$('routeTrafficResult').textContent='Bu güzergâhın TomTom ölçümlerini yükleyebilirsin.';
 if(!map||!atlasRouteData.length)return;
 if(atlasRouteLayer){map.removeLayer(atlasRouteLayer);atlasRouteLayer=null}
 const group=L.layerGroup();let bounds=null;
 atlasRouteData.forEach((r,i)=>{const pts=NC.toLatLon(r.geometry?.coordinates);if(pts.length<2)return;
  const line=L.polyline(pts,{color:i===n?'#22d3ee':'#ffb86b',weight:i===n?6:3,opacity:i===n?.96:.55}).bindTooltip((i+1)+'. güzergâh · '+kmTR((r.distance/1000))+' km');line.on('click',()=>drawRoutes(i));line.addTo(group);if(i===n)bounds=line.getBounds()});
 routeModel=NC.buildModel(atlasRouteData[n]);
 if(routeModel){L.circleMarker(routeModel.pts[0],{radius:7,color:'#0b1e32',fillColor:'#45ddac',fillOpacity:1,weight:2}).bindTooltip('Başlangıç').addTo(group);L.circleMarker(routeModel.pts.at(-1),{radius:7,color:'#0b1e32',fillColor:'#ff6b6b',fillOpacity:1,weight:2}).bindTooltip('Varış').addTo(group);
  for(const v of navVia)L.circleMarker(v,{radius:6,color:'#0b1e32',fillColor:'#ffd36a',fillOpacity:1,weight:2}).bindTooltip('Ara durak').addTo(group)}
 if(mapMode==='3d')chooseMode('physical');
 atlasRouteLayer=group.addTo(map);if(bounds)map.fitBounds(bounds,{padding:[35,35]});
 navRenderSteps();
}
$('clearRoutes').onclick=()=>{navStop('Rota temizlendi.');clearRouteOverlays();if(atlasRouteLayer&&map)map.removeLayer(atlasRouteLayer);atlasRouteLayer=null;atlasRouteData=[];routeModel=null;routeMeta=null;$('routeResults').replaceChildren();$('routeValidation').replaceChildren();$('navInstructions').replaceChildren();$('routeSafetyResult').textContent='Önce rota hesapla.';routeMsg('Rotalar temizlendi.')};

// ---------- Konum (izin, doğruluk, rotaya eşleme) ----------
async function permissionText(){try{const p=await navigator.permissions.query({name:'geolocation'});return {granted:'izin verilmiş',denied:'izin REDDEDİLMİŞ (tarayıcı/Windows ayarından açılmalı)',prompt:'izin sorulacak'}[p.state]||p.state}catch{return 'izin durumu okunamadı'}}
(async()=>{state('locStatus','Konum izleme kapalı · '+await permissionText()+'. Konum yalnız bu sayfada işlenir; geçmişi kaydedilmez. GPS içermeyen dizüstü bilgisayarda konum Wi‑Fi/IP tahminidir.')})();
function drawLive(c){
 if(!map)return;if(liveMarker)map.removeLayer(liveMarker);if(liveAccuracy)map.removeLayer(liveAccuracy);
 liveMarker=L.circleMarker(livePos,{radius:8,color:'#ffffff',fillColor:'#168eff',fillOpacity:.95,weight:3}).addTo(map).bindTooltip('Cihazın bildirdiği konum (ham)');
 liveAccuracy=L.circle(livePos,{radius:Math.max(1,c.accuracy||0),color:'#2c9dff',weight:1,fillOpacity:.07,interactive:false}).addTo(map);
}
function onPosition(p){
 const c=p.coords;livePos=[c.latitude,c.longitude];liveAcc=c.accuracy||0;drawLive(c);
 if($('followLocation').checked&&map)map.panTo(livePos,{animate:true});
 const ac=NC.accuracyClass(liveAcc);
 state('locStatus','Konum: '+new Date(p.timestamp).toLocaleTimeString('tr-TR')+' · Doğruluk: '+ac.text+(c.speed!=null&&c.speed>=0?' · Cihaz hızı '+Math.round(c.speed*3.6)+' km/sa':'')+(c.heading!=null&&!isNaN(c.heading)?' · Yön '+Math.round(c.heading)+'°':''),ac.level==='bad');
 navUpdate(livePos,liveAcc);
}
// v6.1: GPS'siz dizüstü bilgisayarlar için konum alma. Yüksek doğruluk (GPS) zaman aşımında ağ/Wi‑Fi konumuna geçilir.
let watchHigh=true,lastLocErr=null;
const LOC_ERR={1:'Konum izni reddedildi. Adres çubuğundaki konum simgesinden bu siteye izin ver.',2:'Windows konum veremedi. Ayarlar › Gizlilik ve güvenlik › Konum bölümünde “Konum hizmetleri” ve “Masaüstü uygulamalarının konumunuza erişmesine izin ver” AÇIK olmalı (tarayıcı bir masaüstü uygulamasıdır). GPS olmayan cihazda konum Wi‑Fi ile bulunur; Wi‑Fi kapalıysa konum gelmeyebilir.',3:'Konum zaman aşımına uğradı (GPS yok veya Windows konumu geç verdi).'};
function locErrText(e){return LOC_ERR[e&&e.code]||(e&&e.message)||'Konum hatası'}
function startWatch(high){if(liveWatch!==null)navigator.geolocation.clearWatch(liveWatch);watchHigh=high;
 liveWatch=navigator.geolocation.watchPosition(p=>{lastLocErr=null;onPosition(p)},e=>{lastLocErr=e;
  if(e.code===1){navigator.geolocation.clearWatch(liveWatch);liveWatch=null;state('locStatus',locErrText(e),true);return}
  if(watchHigh&&!livePos){state('locStatus','Yüksek doğruluklu (GPS) konum alınamadı; Wi‑Fi/ağ konumuna geçiliyor…');startWatch(false);return}
  state('locStatus',locErrText(e)+(livePos?' Son bilinen konum kullanılmaya devam ediyor.':''),true)},
  {enableHighAccuracy:high,maximumAge:high?3000:30000,timeout:high?15000:30000})}
$('locStart').onclick=()=>{
 if(!navigator.geolocation){state('locStatus','Bu tarayıcıda konum desteği yok.',true);return}
 if(liveWatch!==null){state('locStatus','Konum izleme zaten açık'+(livePos?'.':'; ilk konum bekleniyor…'));return}
 state('locStatus','Konum isteniyor (izin penceresi çıkarsa “İzin ver”)…');startWatch(true);
};
$('locStop').onclick=()=>{if(liveWatch!==null)navigator.geolocation.clearWatch(liveWatch);liveWatch=null;livePos=null;for(const l of [liveMarker,liveAccuracy,snapMarker,snapLine])if(l&&map)map.removeLayer(l);liveMarker=liveAccuracy=snapMarker=snapLine=null;navStop('Konum takibi durduğu için navigasyon durdu.');state('locStatus','Konum izleme durduruldu. Konum verisi silindi (hiçbir yere kaydedilmemişti).')};
function getOnce(high){return new Promise((res,rej)=>navigator.geolocation.getCurrentPosition(res,rej,{enableHighAccuracy:high,timeout:high?15000:25000,maximumAge:60000}))}
function applyLiveStart(){const ac=NC.accuracyClass(liveAcc);setSingleChoice('fromChoices','Konumum ('+ac.text+')',livePos);$('routeFrom').value='Konumum';routeMsg('Başlangıç cihaz konumuna ayarlandı'+(ac.level==='bad'||ac.level==='coarse'?' — ⚠ konum kaba, başlangıç yanlış yola eşlenebilir; gerekirse “Başlangıcı haritadan seç”.':'.'),ac.level==='bad')}
// Tek tıkla: konum yoksa kendisi ister (önce hızlı ağ konumu, olmazsa GPS), sonra izlemeyi de başlatır.
$('locFrom').onclick=async()=>{
 if(livePos){applyLiveStart();return}
 if(!navigator.geolocation){state('locStatus','Bu tarayıcıda konum desteği yok.',true);return}
 const btn=$('locFrom');btn.disabled=true;state('locStatus','Konum alınıyor… (önce Wi‑Fi/ağ konumu, gerekirse GPS; en çok ~40 sn)');
 try{let p;try{p=await getOnce(false)}catch(e){if(e.code===1)throw e;state('locStatus','Ağ konumu alınamadı; GPS deneniyor…');p=await getOnce(true)}
  onPosition(p);applyLiveStart();if(liveWatch===null)startWatch(false);
 }catch(e){lastLocErr=e;state('locStatus','Başlangıç için konum alınamadı: '+locErrText(e),true);routeMsg('Konum alınamadı. Başlangıcı yazarak ara veya “Başlangıcı haritadan seç” düğmesini kullan.',true)}
 finally{btn.disabled=false}};
// Konum hiç alınamazsa: başlangıç noktasını haritaya tıklayarak seç.
$('pickFrom').onclick=()=>{if(typeof pickPoint!=='function')return;pickPoint('routeStatus','Başlangıç noktasına haritada tıkla',p=>{setSingleChoice('fromChoices','Haritada seçilen başlangıç ('+p[0].toFixed(5)+', '+p[1].toFixed(5)+')',p);$('routeFrom').value='Haritada seçilen nokta';routeMsg('Başlangıç haritadan ayarlandı. Varışı seçip rotayı hesapla.')})};

// ---------- Navigasyon ----------
function navRenderSteps(){const box=$('navInstructions');box.replaceChildren();if(!routeModel)return;
 routeModel.steps.forEach((s,i)=>{if(i>80)return;const el=document.createElement('div');el.style.cssText='padding:7px 3px;border-bottom:1px solid #34516b;cursor:pointer';el.textContent=NC.fmtDist(routeModel.stepAlong[i])+' · '+NC.turnText(s)+(s.distance?' · sonra '+NC.fmtDist(s.distance):'');el.title='Haritada göster';el.onclick=()=>{const loc=s.maneuver?.location;if(map&&loc)map.setView([loc[1],loc[0]],Math.max(15,map.getZoom()))};box.append(el)})}
function navStop(msg){navActive=false;navOffCount=0;navHint=undefined;if(snapMarker&&map)map.removeLayer(snapMarker);if(snapLine&&map)map.removeLayer(snapLine);snapMarker=snapLine=null;if(msg)state('navSummary',msg);$('navTurn').textContent='Bir sonraki manevra burada gösterilir.';$('navThen').textContent=''}
function navUpdate(pos,acc){
 if(!navActive||!routeModel)return;
 const pr=NC.project(pos,routeModel,navHint);navHint=pr.idx;
 const rem=Math.max(0,routeModel.total-pr.along),mins=Math.ceil(routeModel.duration*(rem/Math.max(routeModel.total,1))/60);
 const lowAcc=acc>250,offLimit=Math.max(60,acc*1.5),off=!lowAcc&&pr.dist>offLimit;
 navOffCount=off?navOffCount+1:0;
 if(map&&$('navSnap').checked&&pr.dist<=Math.max(50,acc)){if(snapMarker)map.removeLayer(snapMarker);if(snapLine)map.removeLayer(snapLine);
  snapMarker=L.circleMarker(pr.point,{radius:6,color:'#0b1e32',fillColor:'#7dff9b',fillOpacity:1,weight:2}).bindTooltip('Rotaya eşlenmiş konum (seçili rota çizgisine izdüşüm; yol ağı eşlemesi değil)').addTo(map);
  snapLine=L.polyline([pos,pr.point],{color:'#7dff9b',weight:1,dashArray:'3 4',interactive:false}).addTo(map)}
 let txt='Kalan '+NC.fmtDist(rem)+' · ~'+mins+' dk (OSRM, trafiksiz) · rota sapması '+Math.round(pr.dist)+' m · konum '+NC.accuracyClass(acc).text;
 if(lowAcc)txt+=' · ⚠ Konum çok kaba olduğu için rota dışı tespiti ve yeniden hesaplama yapılmıyor.';
 if(rem<40)txt='Varış noktasına yaklaşıldı. '+txt;
 if(navOffCount>=3)txt='⚠ ROTA DIŞINDASIN ('+Math.round(pr.dist)+' m). '+txt;
 state('navSummary',txt,navOffCount>=3);
 const nm=NC.nextManeuver(routeModel,pr.along);
 $('navTurn').textContent=nm?NC.fmtDist(nm.dist)+' sonra: '+NC.turnText(nm.step):'Varış noktasına ilerle';
 $('navThen').textContent=nm&&nm.then?'Ardından '+NC.fmtDist(nm.thenDist)+' sonra: '+NC.turnText(nm.then):'';
 if(navOffCount>=3&&$('navReroute').checked&&Date.now()-navLastReroute>30000&&!navRerouting){
  if(!navigator.onLine){state('navSummary','⚠ Rota dışındasın ve internet yok: yeniden hesaplanamıyor. Çizili rotaya geri dön.',true);return}
  navLastReroute=Date.now();navRecalculate(pos)}
}
async function navRecalculate(pos){if(!navDestination)return;navRerouting=true;$('navTurn').textContent='Rotadan çıkıldı; yeni güzergâh hesaplanıyor…';
 try{const d=await fetchRoutes(pos,navDestination,navVia);applyRoutes(d);navOffCount=0;navHint=undefined;state('navSummary','Yeni güzergâh oluşturuldu ('+displayTime(d.fetched)+').')}
 catch(e){$('navTurn').textContent='Yeni rota alınamadı: '+e.message}finally{navRerouting=false}}
$('navStart').onclick=()=>{if(!routeModel){state('navSummary','Önce başlangıç/varış seçip rota hesapla.',true);return}if(!livePos){state('navSummary','Navigasyon için önce konum izlemeyi başlatıp izin ver.',true);return}
 navDestination=navDestination||routeModel.pts.at(-1);navActive=true;navOffCount=0;navHint=undefined;state('navSummary','Navigasyon etkin.');navUpdate(livePos,liveAcc)};
$('navEnd').onclick=()=>navStop('Navigasyon durduruldu. Konum izleme ayrıca kapatılabilir.');
$('navNorth').onclick=()=>{if(atlasRouteLayer&&map){const l=atlasRouteLayer.getLayers().find(x=>x.getBounds);if(routeModel)map.fitBounds(L.latLngBounds(routeModel.pts),{padding:[35,35]})}};

// ---------- Güzergâh güvenliği: parçalı Overpass, ilerleme, ayrık hata türleri ----------
const kindTR={timeout:'zaman aşımı',rate_limit:'hız sınırı (429)',server:'sunucu hatası',network:'bağlantı yok',invalid:'geçersiz yanıt',canceled:'iptal',client_timeout:'istemci zaman aşımı'};
function safetyRender(){
 const s=safetyState;if(!s)return;const list=$('safetyList');list.replaceChildren();
 const recs=[...s.records.values()].sort((a,b)=>a.km-b.km);
 if(routeWarningsLayer&&map)map.removeLayer(routeWarningsLayer);routeWarningsLayer=L.layerGroup();
 let lastLimit=null;
 for(const x of recs){
  const el=document.createElement('button');el.style.cssText='display:block;width:100%;margin:4px 0;text-align:left';
  const date=x.checkDate?' · kontrol '+x.checkDate:(x.lastEdit?' · son düzenleme '+x.lastEdit.slice(0,10):'');
  if(x.kind==='fixed_camera'){
   const dm=NC.directionMatch(x.direction,x.bearing);const avg=x.enforcement==='average_speed';
   el.style.borderLeft='5px solid '+(avg?'#c18cff':'#ffad35');
   el.textContent=`km ${kmTR(x.km)} · ${avg?'⏱ Ortalama hız koridoru noktası':'📷 Sabit hız denetimi (EDS/kamera)'}${x.corridor?' · '+x.corridor:''}${x.maxspeed?' · sınır '+x.maxspeed:''} · ${dm.text}${date}`;
   const m=L.circleMarker([x.lat,x.lon],{radius:8,color:'#0b1e32',fillColor:avg?'#c18cff':'#ffad35',weight:2,fillOpacity:.95}).bindTooltip((avg?'⏱ Ortalama hız':'📷 Sabit kamera')+' · km '+kmTR(x.km)).bindPopup(esc(el.textContent)+'<br><a target="_blank" rel="noopener" href="'+goodURL(x.sourceUrl)+'">OSM kaydı</a><br><small>OSM kaydıdır; canlı polis konumu değildir, güncelliği doğrulanmamıştır.</small>');
   m.addTo(routeWarningsLayer);el.onclick=()=>{if(map){map.setView([x.lat,x.lon],Math.max(14,map.getZoom()));m.openPopup()}};
  }else{
   const lim=x.maxspeed||((x.maxspeedForward||'?')+'/'+(x.maxspeedBackward||'?'));
   el.style.borderLeft='5px solid #5aa9e6';
   el.textContent=`km ${kmTR(x.km)} · ${x.name||x.ref||x.highway||'Adsız yol'}${x.ref&&x.name?' ('+x.ref+')':''} · hız sınırı ${lim}${x.maxspeedForward||x.maxspeedBackward?' (ileri '+(x.maxspeedForward||x.maxspeed||'?')+' / geri '+(x.maxspeedBackward||x.maxspeed||'?')+')':''}${x.maxspeedType?' · '+x.maxspeedType:''}${date}`;
   if(lim!==lastLimit){L.marker(x.snap,{icon:L.divIcon({className:'',iconSize:[30,30],iconAnchor:[15,15],html:'<div class="limitSign">'+esc(String(x.maxspeed||x.maxspeedForward||'?').replace(/[^0-9a-zA-Z:]/g,'').slice(0,4))+'</div>'})}).bindPopup(esc(el.textContent)+'<br><a target="_blank" rel="noopener" href="'+goodURL(x.sourceUrl)+'">OSM kaydı</a><br><small>Yoldaki levha ve mevzuat esastır.</small>').addTo(routeWarningsLayer);lastLimit=lim}
   el.onclick=()=>{if(map)map.setView(x.snap,Math.max(14,map.getZoom()))};
  }
  list.append(el);
 }
 if($('radarOnMap').checked&&map)routeWarningsLayer.addTo(map);
}
function safetyIngest(j,model){
 for(const x of [...(j.roads||[]),...(j.fixedCameras||[])]){
  if(!Number.isFinite(x.lat)||!Number.isFinite(x.lon)||safetyState.records.has(x.sourceUrl))continue;
  const pr=NC.project([x.lat,x.lon],model);
  // Yol merkezi rotadan uzaksa (uzun yol), rotadaki izdüşüm kullanılır; km yaklaşık.
  safetyState.records.set(x.sourceUrl,Object.assign({},x,{km:pr.along/1000,snap:pr.point,offM:Math.round(pr.dist),bearing:NC.bearingAt(model,pr.idx)}));
 }
}
const ageTR=iso=>{const s=(Date.now()-Date.parse(iso))/1000;if(!Number.isFinite(s))return 'bilinmiyor';if(s<90)return 'az önce';if(s<5400)return Math.round(s/60)+' dk önce';if(s<172800)return Math.round(s/3600)+' saat önce';return Math.round(s/86400)+' gün önce'};
// retryOnly=true: yalnız önceki çalıştırmada başarısız olan parçalar yeniden sorgulanır (başarılı olanlar korunur).
async function runSafety(retryOnly){
 if(safetyAbort){safetyAbort.abort(new DOMException('Kullanıcı sorguyu durdurdu','AbortError'));return}
 const model=routeModel;if(!model){state('routeSafetyResult','Önce güzergâh oluştur.',true);return}
 let parts,todo;
 if(retryOnly&&safetyState&&safetyState.model===model&&safetyState.fails.length){parts=safetyState.parts;todo=safetyState.fails.map(f=>f.i-1);safetyState.fails=[]}
 else{parts=NC.chunks(NC.simplify(model.pts,12),40,12000);todo=parts.map((_,i)=>i);safetyState={model,parts,records:new Map(),fails:[],okParts:new Set(),partMeta:{},total:parts.length,startedAt:new Date()};safetyRender()}
 const btn=$('routeSafetyLookup');const oldTxt='Güzergâhtaki sabit radar ve hız kayıtları';btn.textContent='■ Sorguyu durdur';$('routeSafetyRetry').hidden=true;safetyAbort=new AbortController();const outer=safetyAbort;
 const head=()=>`Kaynak: OSM/Overpass · yalnız seçili rota geometrisi (${parts.length} parça, ≤12 km) · ${kmTR(model.total/1000)} km`;
 try{
  for(const [n,i] of todo.entries()){
   if(outer.signal.aborted)break;const part=parts[i];
   state('routeSafetyResult',head()+`\n⏳ ${retryOnly?'Yeniden deneme ':''}${n+1}/${todo.length} · parça ${i+1} (km ${kmTR(part.startM/1000)}–${kmTR(part.endM/1000)}) sorgulanıyor… Bulunan: ${safetyState.records.size} kayıt`+(safetyState.fails.length?` · başarısız: ${safetyState.fails.length}`:''));
   const c=new AbortController();const onOuter=()=>c.abort(outer.signal.reason);outer.signal.addEventListener('abort',onOuter);
   const t=setTimeout(()=>c.abort(new DOMException('İstemci zaman aşımı (130 sn)','TimeoutError')),130000);
   try{const r=await fetch('/api/route-safety',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({points:part.points}),signal:c.signal});
    if(!r.ok){let j={};try{j=await r.json()}catch{}throw Object.assign(Error(j.error||('HTTP '+r.status)),{kind:j.kind||'server'})}
    const j=await r.json();safetyIngest(j,model);safetyState.okParts.add(i);safetyState.partMeta[i]={server:j.server,cached:!!j.cached,stale:!!j.stale,failKind:j.failKind,at:j.queriedAt};safetyRender();
   }catch(e){const reason=c.signal.reason;const kind=e.kind||(reason&&reason.name==='TimeoutError'?'client_timeout':(e.name==='AbortError'?'canceled':'network'));safetyState.fails.push({i:i+1,from:part.startM/1000,to:part.endM/1000,kind,msg:reason&&reason.message?reason.message:e.message});if(kind==='canceled'){for(const k of todo.slice(n+1))if(!safetyState.okParts.has(k))safetyState.fails.push({i:k+1,from:parts[k].startM/1000,to:parts[k].endM/1000,kind:'canceled',msg:'Sorgulanmadı'});break}}
   finally{clearTimeout(t);outer.signal.removeEventListener('abort',onOuter)}
  }
 }finally{safetyAbort=null;btn.textContent=oldTxt}
 const s=safetyState,recs=[...s.records.values()];const cams=recs.filter(x=>x.kind==='fixed_camera'),lims=recs.filter(x=>x.kind==='speed_limit');
 s.fails.sort((a,b)=>a.i-b.i);
 const okKm=[...s.okParts].reduce((a,i)=>a+(parts[i].endM-parts[i].startM),0)/1000;
 const metas=Object.entries(s.partMeta),fresh=metas.filter(([,m])=>!m.cached).length,cached=metas.filter(([,m])=>m.cached&&!m.stale),stale=metas.filter(([,m])=>m.stale);
 const oldest=metas.map(([,m])=>m.at).filter(Boolean).sort()[0];
 const lines=[head(),`Tamamlanan parça: ${s.okParts.size}/${s.total} · kapsanan ≈${kmTR(okKm)} km`,
  `Veri tazeliği: ${fresh} parça sunucudan yeni alındı · ${cached.length} parça önbellekten`+(oldest?` · en eski veri ${displayTime(oldest)} (${ageTR(oldest)})`:''),
  `Hız sınırı kaydı: ${lims.length} yol parçası (kaydı olmayan kesimlerde sınır TAHMİN EDİLMEZ)`,`Sabit kamera/EDS kaydı: ${cams.filter(x=>x.enforcement!=='average_speed').length} · ortalama hız koridoru noktası: ${cams.filter(x=>x.enforcement==='average_speed').length}`];
 for(const [i,m] of stale)lines.push(`⚠ Parça ${+i+1}: sunucular yanıt vermedi (${kindTR[m.failKind]||m.failKind}); ESKİ önbellek gösteriliyor — alınma ${displayTime(m.at)} (${ageTR(m.at)})`);
 for(const f of s.fails)lines.push(`✖ Parça ${f.i} (km ${kmTR(f.from)}–${kmTR(f.to)}): ${kindTR[f.kind]||f.kind} — ${f.msg}`);
 if(s.fails.length)lines.push('Başarısız parçalar için kayıt YOK DEMEK DEĞİLDİR; veri alınamadı. “Başarısız parçaları yeniden dene” yalnız bu parçaları sorgular; başarılı parçalar önbellekte kalır.');
 lines.push('Kayıtlar OSM katkıcılarınındır; eksik/eski olabilir. Canlı polis çevirmesi konumu verilmez.');
 state('routeSafetyResult',lines.join('\n'),s.fails.length>0&&s.okParts.size===0);
 $('routeSafetyRetry').hidden=!s.fails.length;
}
$('routeSafetyLookup').onclick=()=>runSafety(false);
$('routeSafetyRetry').onclick=()=>runSafety(true);

// ---------- Overpass sunucu ayarları ve önbellek ----------
function ovpShow(v,extra){
 const s=v.settings||{};$('ovpServers').value=(s.servers||[]).join('\n');$('ovpDefaults').checked=s.useDefaults!==false;$('ovpDays').value=String(s.cacheDays||7);
 const c=v.cache||{};const by=Number(c.bytes||0),mb=by<1048576?Math.max(by?1:0,Math.round(by/1024))+' KB':(by/1048576).toLocaleString('tr-TR',{maximumFractionDigits:1})+' MB';
 state('ovpStatus',(extra?extra+'\n':'')+'Etkin sıra: '+(v.active||[]).map((u,i)=>(i+1)+') '+u.replace(/^https?:\/\//,'').replace('/api/interpreter','')).join(' · ')+`\nÖnbellek: ${c.files||0} kayıt · ${mb}`+(c.oldest?` · en eski ${displayTime(c.oldest)}`:'')+` · süre ${s.cacheDays||7} gün\nKonum: ${c.location||'—'}`);
}
async function ovpLoad(){try{const r=await fetch('/api/overpass-settings');if(!r.ok)throw Error(await errorText(r));ovpShow(await r.json())}catch(e){state('ovpStatus','Ayarlar okunamadı: '+e.message,true)}}
async function ovpPost(body){const r=await fetch('/api/overpass-settings',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});if(!r.ok)throw Error(await errorText(r));return r.json()}
$('ovpSave').onclick=async()=>{try{const servers=$('ovpServers').value.split(/\r?\n/).map(x=>x.trim()).filter(Boolean);ovpShow(await ovpPost({op:'save',servers,useDefaults:$('ovpDefaults').checked,cacheDays:Number($('ovpDays').value)}),'✔ Kaydedildi (bu bilgisayarda).')}catch(e){state('ovpStatus','Kaydedilemedi: '+e.message,true)}};
$('ovpTest').onclick=async()=>{const box=$('ovpTestResult');box.textContent='Etkin sunucular küçük bir sorguyla test ediliyor (en çok 20 sn)…';$('ovpTest').disabled=true;
 try{const j=await ovpPost({op:'test'});box.replaceChildren();for(const x of j.results||[]){const d=document.createElement('div');d.className=x.ok?'good':'error';d.textContent=(x.ok?'✔ ':'✖ ')+String(x.server).replace(/^https?:\/\//,'')+' · '+x.ms+' ms'+(x.ok?'':' · '+(kindTR[x.kind]||x.kind)+(x.status?' (HTTP '+x.status+')':''));box.append(d)}const p=document.createElement('div');p.className='sub';p.textContent='Test: '+displayTime(j.testedAt)+' · Tek ölçümdür; genel sunucuların yükü dakikalar içinde değişebilir.';box.append(p)}
 catch(e){box.textContent='Test yapılamadı: '+e.message}finally{$('ovpTest').disabled=false}};
$('ovpClear').onclick=async()=>{if(!confirm('Overpass önbelleği (bu bilgisayardaki hız/kamera sorgu sonuçları) silinsin mi? Kayıtlı yerler ve TomTom anahtarı etkilenmez.'))return;try{const v=await ovpPost({op:'clear-cache'});ovpShow(v,'✔ '+(v.removed||0)+' önbellek kaydı silindi.')}catch(e){state('ovpStatus','Temizlenemedi: '+e.message,true)}};
ovpLoad();
$('radarOnMap').onchange=()=>{if(!routeWarningsLayer||!map)return;if($('radarOnMap').checked)routeWarningsLayer.addTo(map);else map.removeLayer(routeWarningsLayer)};

// ---------- TomTom örnek kesitleri (rota üzerinde konumlu, kırpılmış geometri) ----------
function clearTrafficMap(){if(map&&trafficOverlay)map.removeLayer(trafficOverlay);if(map&&trafficPointsLayer)map.removeLayer(trafficPointsLayer);trafficOverlay=trafficPointsLayer=null;trafficEntries=[];$('trafficSegmentList').replaceChildren()}
function trafficLevel(f){if(f.roadClosure)return {label:'Kapalı',color:'#ff5757'};const a=Number(f.currentSpeed),b=Number(f.freeFlowSpeed);if(!Number.isFinite(a)||!Number.isFinite(b)||b<=0)return {label:'Hız ölçümü',color:'#819bac'};const r=a/b;return r<.5?{label:'Yoğun',color:'#ff6868'}:r<.8?{label:'Yavaş',color:'#ffc44c'}:{label:'Akıcı',color:'#37d18c'}}
function drawTrafficOverlay(){
 if(!map)return;if(trafficOverlay)map.removeLayer(trafficOverlay);if(trafficPointsLayer)map.removeLayer(trafficPointsLayer);
 trafficOverlay=L.layerGroup();trafficPointsLayer=L.layerGroup();const list=$('trafficSegmentList');list.replaceChildren();
 for(const it of trafficEntries){
  const {f,level}=it;const more=`<strong>${it.index}. kesit · rotanın ${kmTR(it.km)}. km'si</strong><br>Yol (OSRM): ${esc(it.road)}<br>Durum: ${esc(level.label)}<br>Ölçülen: ${esc(String(f.currentSpeed??'—'))} km/sa · Serbest akış: ${esc(String(f.freeFlowSpeed??'—'))} km/sa<br>Güven: ${esc(String(f.confidence??'—'))} · Alınma: ${esc(it.at)}<br>${it.pieces.length?'Renkli çizgi: TomTom kesit geometrisinin yalnız rotayla çakışan kısmı':'TomTom geometrisi rotayla çakışmadı; yalnız ölçüm noktası gösteriliyor'}<br>Kaynak: TomTom Traffic Flow · yasal hız sınırı değildir.`;
  for(const p of it.pieces)L.polyline(p,{color:level.color,weight:8,opacity:.8}).bindPopup(more).addTo(trafficOverlay);
  const mk=L.circleMarker(it.point,{radius:8,color:'#071e2e',fillColor:level.color,weight:2,fillOpacity:1}).bindTooltip(it.index+'. kesit · '+kmTR(it.km)+' km · '+it.road,{direction:'top'}).bindPopup(more).addTo(trafficPointsLayer);
  const b=document.createElement('button');b.style.cssText='display:block;width:100%;margin:5px 0;text-align:left;border-left:5px solid '+level.color;
  b.textContent=`${it.index}. kesit · km ${kmTR(it.km)} · ${it.road} · ${level.label} · ${f.currentSpeed??'—'}/${f.freeFlowSpeed??'—'} km/sa (ölçülen/serbest) · ${it.at}${f.roadClosure?' · KAPANIŞ':''}`;
  b.onclick=()=>{if(mapMode==='3d')chooseMode('physical');map.setView(it.point,Math.max(13,map.getZoom()));mk.openPopup()};list.append(b);
 }
 if($('trafficOnMap').checked){trafficOverlay.addTo(map);trafficPointsLayer.addTo(map)}
}
$('trafficOnMap').onchange=drawTrafficOverlay;
$('routeTrafficLookup').onclick=async()=>{
 const model=routeModel;if(!model)return state('routeTrafficResult','Önce rota oluştur.',true);
 clearTrafficMap();const btn=$('routeTrafficLookup');btn.disabled=true;const n=Math.max(3,Math.min(12,Math.round(model.total/20000)+2));
 const lines=[`TOMTOM · seçili rota üzerinde ${n} örnek kesit (eşit km aralığı)`,'Örnekler arası kesimler ölçülmemiştir; tam rota trafik tahmini veya trafikli ETA değildir.'];
 try{for(let i=0;i<n;i++){
   const along=model.total*i/(n-1),pt=NC.pointAt(model,along),road=NC.roadName(NC.stepAt(model,along)),km=along/1000;
   state('routeTrafficResult',lines.join('\n')+`\n⏳ ${i+1}/${n} kesit sorgulanıyor…`);
   try{const c=new AbortController(),t=setTimeout(()=>c.abort(new DOMException('İstemci zaman aşımı','TimeoutError')),15000);let r;
    try{r=await fetch('/api/traffic',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({lat:pt.point[0],lon:pt.point[1]}),signal:c.signal})}finally{clearTimeout(t)}
    if(!r.ok)throw Error(await errorText(r));
    const at=new Date(r.headers.get('X-Data-Fetched')||Date.now()).toLocaleTimeString('tr-TR');const f=(await r.json()).flowSegmentData;if(!f)throw Error('Ölçüm bulunamadı');
    const raw=f.coordinates?.coordinate,seg=Array.isArray(raw)?raw.map(v=>[Number(v.latitude),Number(v.longitude)]).filter(p=>p.every(Number.isFinite)):[];
    const pieces=seg.length>1?NC.clipToRoute(seg,model,along,60,1500):[];
    const level=trafficLevel(f);trafficEntries.push({index:i+1,km,road,point:pt.point,f,level,pieces,at});
    lines.push(`${i+1}. kesit · km ${kmTR(km)} · ${road}: ${level.label} · ${f.currentSpeed??'—'} km/sa (serbest ${f.freeFlowSpeed??'—'}) · ${at}${f.roadClosure?' · KAPANIŞ BİLDİRİMİ':''}`);drawTrafficOverlay();
   }catch(e){lines.push(`${i+1}. kesit · km ${kmTR(km)} · ${road}: ${e.name==='AbortError'||e.name==='TimeoutError'?'zaman aşımı':e.message}`)}
   if(i===0&&!trafficEntries.length&&/anahtar/i.test(lines.at(-1)))break;
  }
  lines.push('Kaynak: TomTom Traffic Flow · Hızlar yasal sınır değildir. Renkli çizgi yalnız rotayla çakışan TomTom geometrisidir.');
  state('routeTrafficResult',lines.join('\n'),trafficEntries.length===0);
 }finally{btn.disabled=false}
};

// ---------- Yer kartı → rota, AI bağlamaları ----------
$('placeRoute').onclick=()=>{if(!selectedPlace)return;$('routeNeighborhood').checked=true;$('routeCityCenter').checked=false;setSingleChoice('toChoices',(selectedPlace.name||'Seçilen yer')+' · haritada seçildi',[selectedPlace.lat,selectedPlace.lon]);$('routeTo').value=selectedPlace.name||'Haritada seçilen konum';
 routeMsg('Varış haritada seçilen konuma ayarlandı. Başlangıç seç veya konumunu başlangıç yap, sonra rota hesapla.');$('navCard').scrollIntoView({behavior:'smooth',block:'start'})};
function aiAttach(text){$('aiInput').value=text;$('aiInput').focus();$('aiInput').scrollIntoView({behavior:'smooth',block:'center'});if($('aiModel').value){runAI('analysis')}else{aiOut.textContent='Analiz verisi hazır. Önce yerel modelleri bulup model seç.'}}
$('placeAI').onclick=()=>{if(!selectedPlace)return;const p=selectedPlace,d=p.raw||{},a=d.address||{};
 aiAttach('Yalnızca aşağıdaki doğrulanabilir OpenStreetMap kaydına dayanarak seçili yerin ne olduğunu Türkçe açıkla. Eksik bilgileri tahmin etme.\nYer: '+p.name+'\nTür: '+(d.type||d.addresstype||'bilinmiyor')+'\nAdres: '+(d.display_name||'bulunamadı')+'\nÜlke: '+(a.country||'bilinmiyor')+'\nKoordinat: '+p.lat.toFixed(5)+', '+p.lon.toFixed(5)+'\nKaynak: OpenStreetMap / Nominatim.')};
$('aiRouteData').onclick=()=>{const r=atlasRouteData[selectedRouteIndex];if(!r||!routeModel){aiOut.textContent='Önce doğrulanmış bir rota hesapla.';return}
 const steps=routeModel.steps.slice(0,24).map((s,i)=>'km '+kmTR((routeModel.stepAlong[i]/1000))+': '+NC.turnText(s)).join('\n');
 aiAttach('Aşağıdaki OSRM hesaplamasını Türkçe özetle; listede olmayan yol, yer, süre veya trafik bilgisi üretme.\nKaynak: '+(routeMeta?.source||'OSRM')+' · Sorgu: '+(routeMeta?.fetched||'')+'\nMesafe: '+kmTR((r.distance/1000))+' km\nTahmini süre: '+Math.round(r.duration/60)+' dakika (canlı trafik yok)\nAdımlar:\n'+steps)};
$('aiRegionData').onclick=()=>{const [south,west,north,east]=visibleAreaBounds();const p=lastPopulation;
 aiAttach('Yalnızca uygulamada mevcut veri özetini analiz et; yeni olay ya da konum uydurma.\nGörünen sınırlar: '+[south,west,north,east].map(x=>x.toFixed(3)).join(', ')+'\nHaritada yüklenen uçak sayısı: '+(layers.planes?.getLayers()?.length||0)+'\nHavalimanı sayısı: '+(layers.airports?.getLayers()?.length||0)+'\nUydu noktaları: '+(layers.satellites?.getLayers()?.length||0)+'\nNüfus taraması: '+(p?'Yapıldı':'Bu bölge için yapılmadı')+'\nUyarı: bu sayılar yalnızca o an yüklenen kayıtları temsil eder.')};
$('placeNear').onclick=()=>{const p=selectedPlace;if(!p||!Number.isFinite(p.lat)){$('placeNearInfo').textContent='Önce haritadan bir konum seç.';return}
 const near=f=>f.geometry?.coordinates&&NC.meters([p.lat,p.lon],[f.geometry.coordinates[1],f.geometry.coordinates[0]])<=50000;
 $('placeNearInfo').textContent=`Seçilen koordinatın yaklaşık 50 km çevresi: haritada yüklenmiş ${(planeFeatures||[]).filter(near).length} uçak, ${(airportFeatures||[]).filter(near).length} havalimanı kaydı. Yalnızca mevcut katman verisidir.`};

// AI yönlendirici: rota/deprem soruları doğrulanmış API'ye; diğerleri "kaynaksız" etiketiyle modele.
async function askRouted(){
 const model=$('aiModel').value,q=$('aiInput').value.trim();if(!q){aiOut.textContent='Soru veya metin gir.';return}
 aiOut.textContent='Soru yönlendiriliyor (rota/mesafe → OSRM, deprem → USGS)…';
 try{const r=await fetch('/api/ai-ask',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({model,question:q})});if(!r.ok)throw Error(await errorText(r));const a=await r.json();
  if(a.intent?.kind==='general'){if(!model){aiOut.textContent=a.answer+'\n\nSerbest analiz için önce yerel model seç.';return}await runAI('analysis');aiOut.textContent='⚠ KAYNAKSIZ serbest model analizi — doğrulanmamış; yer/mesafe/rota bilgisi için kullanma.\n\n'+aiOut.textContent;return}
  let t=(a.verified?'✔ Doğrulanmış yanıt':'✖ Doğrulanamadı')+' · Yöntem: '+a.method+'\n\n'+a.answer;
  if(a.summary)t+='\n\nModel özeti (kanıttaki sayı ve il adlarıyla karşılaştırıldı, geçti):\n'+a.summary;
  if(a.rejected)t+='\n\n'+a.rejected;
  if(a.sources?.length)t+='\n\nKaynaklar:\n'+a.sources.map(s=>'• '+s.name+(s.url?' — '+s.url:'')+(s.fetched?' ('+displayTime(s.fetched)+')':'')).join('\n');
  aiOut.textContent=t;
 }catch(e){aiOut.textContent='Yönlendirici hatası: '+e.message}}
$('aiSummarize').onclick=askRouted;

// ---------- v6.1: Canlı trafik (TomTom; anahtar yerel sunucuda) ----------
let liveTrafficLayer=null,liveTrafficTimer=null,routeIncState=null,incidentLayer=null,navTrafficTimer=null;
const incColor=c=>({8:'#ff2d2d',7:'#ff7a00',1:'#ff4fd8',14:'#ff4fd8',6:'#ffc44c',9:'#4aa8ff'}[c]||'#c0c0c0');
$('liveTrafficTiles').onchange=()=>{if(!map)return;
 if($('liveTrafficTiles').checked){ensureFlat();liveTrafficLayer=L.tileLayer('/api/traffic-tile/{z}/{x}/{y}.png?style=relative0&t={t}',{t:()=>Math.floor(Date.now()/120000),minZoom:6,maxZoom:18,opacity:.9,zIndex:350,attribution:'Canlı trafik © TomTom'}).addTo(map);
  let errs=0;liveTrafficLayer.on('tileerror',()=>{if(++errs===1)state('liveTrafficStatus','Trafik karoları yüklenemedi (anahtar, kota veya bağlantı). Yol trafiği kartında anahtar durumunu kontrol et.',true)});
  liveTrafficTimer=setInterval(()=>liveTrafficLayer&&liveTrafficLayer.redraw(),120000);
  state('liveTrafficStatus','Canlı akış katmanı açık (2 dk\'da bir yenilenir; yakınlaştırma 6+). Yeşil: akıcı · turuncu/kırmızı: yavaş/yoğun. Her karo TomTom kotandan düşer.')}
 else{if(liveTrafficLayer)map.removeLayer(liveTrafficLayer);liveTrafficLayer=null;clearInterval(liveTrafficTimer);state('liveTrafficStatus','Canlı akış katmanı kapalı.')}};
function ensureFlat(){if(mapMode==='3d')chooseMode('physical')}
// Rotayı ≤60 km parçalara bölüp her parçanın kutusunda olay sorgular; rotaya ≤150 m olan olayları km'siyle döndürür.
async function incidentsAlong(model,fromAlong=0){const parts=NC.chunks(NC.simplify(model.pts,30),400,60000);const seen=new Map();let fails=0,fetched=null;
 for(const p of parts){if(p.endM<fromAlong)continue;const la=p.points.map(x=>x[0]),lo=p.points.map(x=>x[1]),pad=0.02;
  const q=`south=${(Math.min(...la)-pad).toFixed(4)}&west=${(Math.min(...lo)-pad).toFixed(4)}&north=${(Math.max(...la)+pad).toFixed(4)}&east=${(Math.max(...lo)+pad).toFixed(4)}`;
  try{const r=await fetch('/api/traffic-incidents?'+q);if(!r.ok)throw Error(await errorText(r));const j=await r.json();fetched=j.fetched;
   for(const x of j.incidents){if(seen.has(x.id))continue;let best=null,hint;for(const pt of x.line){const pr=NC.project(pt,model,hint);hint=pr.idx;if(!best||pr.dist<best.dist)best=pr}
    if(best&&best.dist<=150&&best.along>=fromAlong-200)seen.set(x.id,Object.assign({},x,{km:best.along/1000,offM:Math.round(best.dist)}))}}catch(e){fails++;if(/anahtar|yetki|kota/i.test(e.message))throw e}}
 return {list:[...seen.values()].sort((a,b)=>a.km-b.km),fails,parts:parts.length,fetched}}
function drawIncidents(list){if(!map)return;if(incidentLayer)map.removeLayer(incidentLayer);incidentLayer=L.layerGroup();const box=$('incidentList');box.replaceChildren();
 for(const x of list){const html=`<b>${esc(x.label)}</b> · gecikme: ${esc(x.magnitude)}${x.delaySec?' (+'+Math.round(x.delaySec/60)+' dk)':''}<br>${esc(x.description||'')}<br>${esc(x.from||'')}${x.to?' → '+esc(x.to):''}${x.roads?.length?' · '+esc(x.roads.join(', ')):''}<br>Rotanın ${kmTR(x.km)}. km'si · ${x.lengthM?Math.round(x.lengthM)+' m uzunluk · ':''}başlangıç ${x.start?displayTime(x.start):'—'}<br><small>Kaynak: TomTom (resmî duyuru değildir)</small>`;
  if(x.line.length>1)L.polyline(x.line,{color:incColor(x.category),weight:7,opacity:.85}).bindPopup(html).addTo(incidentLayer);
  L.circleMarker([x.lat,x.lon],{radius:7,color:'#0b1e32',weight:2,fillColor:incColor(x.category),fillOpacity:1}).bindTooltip(x.label+' · km '+kmTR(x.km)).bindPopup(html).addTo(incidentLayer);
  const b=document.createElement('button');b.style.cssText='display:block;width:100%;margin:4px 0;text-align:left;border-left:5px solid '+incColor(x.category);b.textContent=`km ${kmTR(x.km)} · ${x.label} · ${x.description||''}${x.delaySec?' · +'+Math.round(x.delaySec/60)+' dk':''}`;b.onclick=()=>{ensureFlat();map.setView([x.lat,x.lon],Math.max(14,map.getZoom()))};box.append(b)}
 incidentLayer.addTo(map)}
$('routeIncidents').onclick=async()=>{const model=routeModel;if(!model){state('incidentResult','Önce rota hesapla.',true);return}const btn=$('routeIncidents');btn.disabled=true;state('incidentResult','Rota boyunca TomTom olayları sorgulanıyor…');
 try{const r=await incidentsAlong(model);routeIncState=r;drawIncidents(r.list);const cl=r.list.filter(x=>x.category===8).length;
  state('incidentResult',`Rota üzerinde (≤150 m) ${r.list.length} trafik olayı · yol kapalı: ${cl} · kaza/arıza: ${r.list.filter(x=>x.category===1||x.category===14).length} · yol çalışması: ${r.list.filter(x=>x.category===9).length}${r.fails?` · ${r.fails}/${r.parts} parça alınamadı`:''} · ${r.fetched?displayTime(r.fetched):''}\nKaynak: TomTom Traffic Incidents. Kapanış varsa yeniden rota için “Rotayı temizle” yerine ara durakla alternatif dene; genel OSRM sunucusu kapanışları bilmez.`,cl>0)}
 catch(e){state('incidentResult','Trafik olayları alınamadı: '+e.message,true)}finally{btn.disabled=false}};
async function liveEta(fromPoint){const a=fromPoint||selPoint('fromChoices'),b=navDestination||selPoint('toChoices');if(!a||!b)throw Error('Başlangıç ve varış gerekli');
 const r=await fetch('/api/traffic-eta',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({points:[a,...navVia,b]})});if(!r.ok)throw Error(await errorText(r));return r.json()}
$('trafficEtaBtn').onclick=async()=>{state('etaResult','TomTom canlı trafikli süre hesaplanıyor…');try{const j=await liveEta();const osrm=routeModel?routeModel.distance/1000:null;
 const diff=osrm?Math.abs(j.lengthKm-osrm)/osrm:0;
 state('etaResult',`TomTom canlı trafikle: ${j.liveMin} dk (trafik gecikmesi ${j.delayMin} dk · trafiksiz ${j.noTrafficMin} dk) · ${String(j.lengthKm).replace('.',',')} km · tahmini varış ${new Date(j.arrival).toLocaleTimeString('tr-TR',{hour:'2-digit',minute:'2-digit'})}`+(osrm?`\nOSRM rotası ${kmTR(osrm)} km · ~${Math.round(routeModel.duration/60)} dk (trafiksiz).`+(diff>0.1?' ⚠ Mesafeler %'+Math.round(diff*100)+' farklı: TomTom başka bir yoldan hesaplıyor olabilir.':' Mesafeler uyumlu; aynı ana yol büyük olasılıkla.'):'')+`\nKaynak: TomTom Routing (traffic=true) · ${displayTime(j.fetched)}`)}catch(e){state('etaResult','Canlı süre alınamadı: '+e.message,true)}};
// Navigasyon sırasında 5 dk'da bir: kalan rotadaki olaylar + canlı trafikli kalan süre
async function navTrafficTick(){if(!navActive||!$('navLiveTraffic').checked||!routeModel||!livePos)return;if(!navigator.onLine){state('navTraffic','İnternet yok: canlı trafik yenilenemiyor.',true);return}
 const pr=NC.project(livePos,routeModel,navHint);const parts=[];
 try{const r=await incidentsAlong(routeModel,pr.along);drawIncidents(r.list);const next=r.list.find(x=>x.km*1000>pr.along);
  parts.push(next?`⚠ ${NC.fmtDist(next.km*1000-pr.along)} ileride: ${next.label}${next.description?' · '+next.description:''}${next.delaySec?' (+'+Math.round(next.delaySec/60)+' dk)':''}`:'Kalan rotada kayıtlı trafik olayı yok.')}catch(e){parts.push('Olaylar alınamadı: '+e.message)}
 try{const j=await liveEta(livePos);parts.push(`Canlı trafikli kalan süre (TomTom): ${j.liveMin} dk · gecikme ${j.delayMin} dk`)}catch(e){parts.push('Canlı süre alınamadı: '+e.message)}
 state('navTraffic',parts.join('\n')+' · '+new Date().toLocaleTimeString('tr-TR',{hour:'2-digit',minute:'2-digit'}),/⚠/.test(parts[0]))}
const v61NavStart=$('navStart').onclick;$('navStart').onclick=()=>{v61NavStart();if(navActive){clearInterval(navTrafficTimer);navTrafficTimer=setInterval(navTrafficTick,300000);navTrafficTick()}};
const v61NavEnd=$('navEnd').onclick;$('navEnd').onclick=()=>{clearInterval(navTrafficTimer);v61NavEnd();state('navTraffic','')};
