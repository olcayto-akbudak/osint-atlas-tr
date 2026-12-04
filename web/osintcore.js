// OSINT Atlas TR v6.1 — OsintCore: DOM'dan bağımsız OSINT hesaplamaları (Node ile test edilir: node web/osintcore.test.js)
const OsintCore=(()=>{
 const D2R=Math.PI/180,R=6371008.8;
 const hav=(a,b)=>{const dp=(b[0]-a[0])*D2R,dl=(b[1]-a[1])*D2R,x=Math.sin(dp/2)**2+Math.cos(a[0]*D2R)*Math.cos(b[0]*D2R)*Math.sin(dl/2)**2;return 2*R*Math.asin(Math.min(1,Math.sqrt(x)))};

 // ---------- 1) GPS karıştırma göstergesi (ADS-B NIC / NACp) ----------
 // Yöntem gpsjam.org yaklaşımına benzer: düşük konum doğruluğu bildiren uçakların hücre içindeki oranı.
 function gpsQuality(a){
  const nic=Number(a.nic),nacp=Number(a.nac_p),seen=Number(a.seen_pos);
  if(!Number.isFinite(Number(a.lat))||!Number.isFinite(Number(a.lon)))return null;
  if(Number.isFinite(seen)&&seen>60)return null;               // bayat konum
  if(a.alt_baro==='ground')return null;                         // yerdeki uçaklar sayılmaz
  if(!Number.isFinite(nic)&&!Number.isFinite(nacp))return null; // ADS-B sürüm 0 / MLAT: ölçülemez
  if(a.mlat&&a.mlat.length)return null;
  const reasons=[];if(Number.isFinite(nacp)&&nacp<8)reasons.push('NACp '+nacp);if(Number.isFinite(nic)&&nic<7)reasons.push('NIC '+nic);if(a.gpsOkBefore)reasons.push('GPS kaybı bildirildi');
  return {bad:reasons.length>0,reasons};
 }
 function gpsGrid(samples,cellDeg=0.5){
  const cells=new Map();
  for(const s of samples){const q=gpsQuality(s);if(!q)continue;const la=Math.floor(Number(s.lat)/cellDeg),lo=Math.floor(Number(s.lon)/cellDeg),k=la+':'+lo;
   let c=cells.get(k);if(!c){c={s:la*cellDeg,w:lo*cellDeg,n:(la+1)*cellDeg,e:(lo+1)*cellDeg,total:0,bad:0,hex:new Set(),badHex:new Set()};cells.set(k,c)}
   // aynı uçak birden çok örnekte varsa uçak bazında say
   if(!c.hex.has(s.hex)){c.hex.add(s.hex);c.total++}
   if(q.bad&&!c.badHex.has(s.hex)){c.badHex.add(s.hex);c.bad++}}
  return [...cells.values()].map(c=>{const ratio=c.total?c.bad/c.total:0;const level=c.total<3?'yetersiz':ratio>=0.1?'yüksek':ratio>=0.02?'orta':'düşük';return {s:c.s,w:c.w,n:c.n,e:c.e,total:c.total,bad:c.bad,ratio,level}});
 }
 // ---------- 2) Acil durum kodları ----------
 const SQUAWK={'7500':'Yasa dışı müdahale / kaçırma (7500)','7600':'Telsiz iletişim kaybı (7600)','7700':'Genel acil durum (7700)'};
 const EMERG={general:'Genel acil durum',lifeguard:'Tıbbi acil durum',minfuel:'Asgari yakıt',nordo:'Telsiz iletişim kaybı',unlawful:'Yasa dışı müdahale',downed:'Düşmüş uçak',reserved:'Ayrılmış kod'};
 function squawkAlerts(list){const out=[];for(const a of list||[]){const sq=String(a.squawk||''),em=String(a.emergency||'none');const labels=[];if(SQUAWK[sq])labels.push(SQUAWK[sq]);if(em&&em!=='none'&&EMERG[em])labels.push('Acil durum alanı: '+EMERG[em]);if(labels.length)out.push({hex:a.hex,flight:String(a.flight||'').trim(),squawk:sq,emergency:em,labels,lat:a.lat,lon:a.lon,alt:a.alt_baro})}return out}

 // ---------- 3) Güneş konumu ve gölge (SunCalc / NOAA yaklaşımı) ----------
 const dayMs=864e5,J1970=2440588,J2000=2451545,e=D2R*23.4397;
 function sunPosition(date,lat,lon){const d=(date.valueOf()/dayMs-0.5+J1970)-J2000,M=D2R*(357.5291+0.98560028*d),C=D2R*(1.9148*Math.sin(M)+0.02*Math.sin(2*M)+0.0003*Math.sin(3*M)),L=M+C+D2R*102.9372+Math.PI;
  const dec=Math.asin(Math.sin(e)*Math.sin(L)),ra=Math.atan2(Math.sin(L)*Math.cos(e),Math.cos(L)),lw=D2R*-lon,phi=D2R*lat,H=D2R*(280.16+360.9856235*d)-lw-ra;
  const alt=Math.asin(Math.sin(phi)*Math.sin(dec)+Math.cos(phi)*Math.cos(dec)*Math.cos(H));
  const az=Math.atan2(Math.sin(H),Math.cos(H)*Math.sin(phi)-Math.tan(dec)*Math.cos(phi));
  return {altitude:alt/D2R,azimuth:((az/D2R)+180+360)%360}} // azimut kuzeyden saat yönünde
 function shadow(date,lat,lon,heightM=1){const p=sunPosition(date,lat,lon);if(p.altitude<=0)return {...p,shadowAzimuth:null,shadowLength:null,night:true};return {...p,shadowAzimuth:(p.azimuth+180)%360,shadowLength:heightM/Math.tan(p.altitude*D2R),ratio:1/Math.tan(p.altitude*D2R),night:false}}
 // Ölçülen gölge yönü (ve isteğe bağlı boy/gölge oranı) ile uyumlu saat aralıkları (verilen UTC gün, dakikalık tarama)
 function shadowTimes(dayStartUtcMs,lat,lon,shadowAz,tolDeg=5,ratio=null,ratioTol=0.15){const out=[];let cur=null;
  for(let m=0;m<=1440;m++){const t=dayStartUtcMs+m*6e4,s=shadow(new Date(t),lat,lon);let ok=!s.night&&Math.abs(((s.shadowAzimuth-shadowAz)%360+540)%360-180)<=tolDeg;
   if(ok&&ratio!=null)ok=Math.abs(s.ratio-ratio)/ratio<=ratioTol;
   if(ok){if(!cur)cur={start:t,end:t,best:t,bestErr:1e9};cur.end=t;const err=Math.abs(((s.shadowAzimuth-shadowAz)%360+540)%360-180);if(err<cur.bestErr){cur.bestErr=err;cur.best=t}}else if(cur){out.push(cur);cur=null}}
  if(cur)out.push(cur);return out}

 // ---------- 4) EXIF (JPEG) okuyucu ----------
 function parseExif(buf){
  const v=new DataView(buf instanceof ArrayBuffer?buf:buf.buffer.slice(buf.byteOffset,buf.byteOffset+buf.byteLength));
  if(v.byteLength<4||v.getUint16(0)!==0xFFD8)return {ok:false,error:'JPEG değil (EXIF yalnız JPEG için okunur; HEIC/PNG desteklenmez)'};
  let off=2;
  while(off+4<=v.byteLength){const marker=v.getUint16(off);if((marker&0xFF00)!==0xFF00)break;const len=v.getUint16(off+2);
   if(marker===0xFFE1&&off+10<=v.byteLength&&v.getUint32(off+4)===0x45786966&&v.getUint16(off+8)===0)return readTiff(v,off+10);
   if(marker===0xFFDA)break;off+=2+len}
  return {ok:false,error:'EXIF bölümü yok (sosyal medya platformları genellikle siler)'};
 }
 function readTiff(v,t){
  const le=v.getUint16(t)===0x4949;if(!le&&v.getUint16(t)!==0x4D4D)return {ok:false,error:'Bozuk TIFF başlığı'};
  const u16=o=>v.getUint16(o,le),u32=o=>v.getUint32(o,le),size={1:1,2:1,3:2,4:4,5:8,7:1,9:4,10:8};
  const val=(o)=>{const type=u16(o+2),cnt=u32(o+4),bytes=(size[type]||1)*cnt,p=bytes<=4?o+8:t+u32(o+8);if(p+bytes>v.byteLength)return null;
   if(type===2){let s='';for(let i=0;i<cnt;i++){const c=v.getUint8(p+i);if(!c)break;s+=String.fromCharCode(c)}return s.trim()}
   if(type===3)return cnt===1?u16(p):Array.from({length:cnt},(_,i)=>u16(p+2*i));
   if(type===4)return cnt===1?u32(p):Array.from({length:cnt},(_,i)=>u32(p+4*i));
   if(type===5||type===10){const r=Array.from({length:cnt},(_,i)=>{const a=type===5?u32(p+8*i):v.getInt32(p+8*i,le),b=type===5?u32(p+8*i+4):v.getInt32(p+8*i+4,le);return b?a/b:0});return cnt===1?r[0]:r}
   if(type===1||type===7)return Array.from({length:cnt},(_,i)=>v.getUint8(p+i));return null};
  const ifd=(o)=>{const tags={};if(o<=0||o+2>v.byteLength)return tags;const n=u16(o);for(let i=0;i<n;i++){const e=o+2+i*12;if(e+12>v.byteLength)break;tags[u16(e)]=val(e)}return tags};
  const ifd0=ifd(t+u32(t+4)),exif=ifd0[0x8769]?ifd(t+ifd0[0x8769]):{},gps=ifd0[0x8825]?ifd(t+ifd0[0x8825]):{};
  const out={ok:true,make:ifd0[0x010F]||null,model:ifd0[0x0110]||null,software:ifd0[0x0131]||null,dateTime:ifd0[0x0132]||null,dateTimeOriginal:exif[0x9003]||null,offsetTimeOriginal:exif[0x9011]||null,orientation:ifd0[0x0112]||null,gps:null};
  const dms=a=>Array.isArray(a)&&a.length===3?a[0]+a[1]/60+a[2]/3600:null;
  const lat=dms(gps[2]),lon=dms(gps[4]);
  if(lat!=null&&lon!=null){const la=(gps[1]==='S'?-1:1)*lat,lo=(gps[3]==='W'?-1:1)*lon;
   if(Math.abs(la)<=90&&Math.abs(lo)<=180&&!(la===0&&lo===0)){out.gps={lat:la,lon:lo,alt:typeof gps[6]==='number'?(Array.isArray(gps[5])&&gps[5][0]===1?-1:1)*gps[6]:null,date:gps[29]||null,time:Array.isArray(gps[7])?gps[7].map(x=>String(Math.floor(x)).padStart(2,'0')).join(':'):null,direction:typeof gps[17]==='number'?gps[17]:null}}}
  return out;
 }

 // ---------- 5) Görüş alanı (viewshed) ----------
 // sampler(lat,lon) → metre yükseklik (yoksa NaN). Dünya eğriliği + kırılma (k=0.13) düzeltmesi uygulanır.
 function viewshed(sampler,obs,{observerH=2,targetH=2,radiusM=5000,rays=360,stepM=30,grid=161}={}){
  const e0=sampler(obs.lat,obs.lon);if(!Number.isFinite(e0))return {ok:false,error:'Gözlem noktasında yükseklik verisi yok'};
  const vis=new Int8Array(grid*grid).fill(-1),half=(grid-1)/2,cell=radiusM/half,mLat=110540,mLon=111320*Math.cos(obs.lat*D2R);
  const eye=e0+observerH,kc=(1-0.13)/(2*R);let visibleCells=0,seenCells=0;
  for(let r=0;r<rays;r++){const a=2*Math.PI*r/rays,sx=Math.sin(a),cy=Math.cos(a);let maxSlope=-Infinity;
   for(let d=stepM;d<=radiusM;d+=stepM){const dx=sx*d,dy=cy*d,lat=obs.lat+dy/mLat,lon=obs.lon+dx/mLon;let h=sampler(lat,lon);if(!Number.isFinite(h))continue;h-=kc*d*d;
    const tSlope=(h+targetH-eye)/d,visible=tSlope>=maxSlope,gSlope=(h-eye)/d;if(gSlope>maxSlope)maxSlope=gSlope;
    const gx=Math.round(half+dx/cell),gy=Math.round(half-dy/cell);if(gx<0||gy<0||gx>=grid||gy>=grid)continue;const k=gy*grid+gx;
    if(vis[k]===-1)seenCells++;if(visible&&vis[k]!==1){vis[k]=1;visibleCells++}else if(vis[k]===-1)vis[k]=0}}
  const dLat=radiusM/mLat,dLon=radiusM/mLon;
  return {ok:true,grid,vis,observerElev:e0,bounds:[[obs.lat-dLat,obs.lon-dLon],[obs.lat+dLat,obs.lon+dLon]],visibleRatio:seenCells?visibleCells/seenCells:0}}
 // Terrarium kodlu DEM pikseli → metre
 const terrarium=(r,g,b)=>r*256+g+b/256-32768;

 // ---------- 6) Koordinatlar: DMS, UTM, MGRS ----------
 function toDMS(v,isLat){const h=isLat?(v>=0?'K':'G'):(v>=0?'D':'B'),a=Math.abs(v);let d=Math.floor(a),m=Math.floor((a-d)*60),s=((a-d)*60-m)*60;if(s>=59.995){s=0;m++}if(m>=60){m=0;d++}return d+'°'+String(m).padStart(2,'0')+"'"+s.toFixed(2).padStart(5,'0')+'"'+h}
 const A=6378137,F=1/298.257223563,K0=0.9996,E2=F*(2-F),EP2=E2/(1-E2);
 function toUTM(lat,lon){if(lat<-80||lat>84)return null;let zone=Math.floor((lon+180)/6)+1;if(zone>60)zone=60;
  if(lat>=56&&lat<64&&lon>=3&&lon<12)zone=32; // Norveç istisnası
  const lon0=((zone-1)*6-180+3)*D2R,phi=lat*D2R,lam=lon*D2R,N=A/Math.sqrt(1-E2*Math.sin(phi)**2),T=Math.tan(phi)**2,C=EP2*Math.cos(phi)**2,Aa=Math.cos(phi)*(lam-lon0);
  const M=A*((1-E2/4-3*E2**2/64-5*E2**3/256)*phi-(3*E2/8+3*E2**2/32+45*E2**3/1024)*Math.sin(2*phi)+(15*E2**2/256+45*E2**3/1024)*Math.sin(4*phi)-(35*E2**3/3072)*Math.sin(6*phi));
  const x=K0*N*(Aa+(1-T+C)*Aa**3/6+(5-18*T+T*T+72*C-58*EP2)*Aa**5/120)+500000;
  let y=K0*(M+N*Math.tan(phi)*(Aa*Aa/2+(5-T+9*C+4*C*C)*Aa**4/24+(61-58*T+T*T+600*C-330*EP2)*Aa**6/720));if(lat<0)y+=10000000;
  const band='CDEFGHJKLMNPQRSTUVWXX'[Math.floor((lat+80)/8)];return {zone,band,hemisphere:lat<0?'S':'N',easting:x,northing:y}}
 function fromUTM(zone,hemisphere,x,y){const lon0=((zone-1)*6-180+3)*D2R;x-=500000;if(hemisphere==='S')y-=10000000;const M=y/K0,mu=M/(A*(1-E2/4-3*E2**2/64-5*E2**3/256)),e1=(1-Math.sqrt(1-E2))/(1+Math.sqrt(1-E2));
  const p1=mu+(3*e1/2-27*e1**3/32)*Math.sin(2*mu)+(21*e1**2/16-55*e1**4/32)*Math.sin(4*mu)+(151*e1**3/96)*Math.sin(6*mu)+(1097*e1**4/512)*Math.sin(8*mu);
  const N1=A/Math.sqrt(1-E2*Math.sin(p1)**2),T1=Math.tan(p1)**2,C1=EP2*Math.cos(p1)**2,R1=A*(1-E2)/(1-E2*Math.sin(p1)**2)**1.5,D=x/(N1*K0);
  const lat=p1-(N1*Math.tan(p1)/R1)*(D*D/2-(5+3*T1+10*C1-4*C1*C1-9*EP2)*D**4/24+(61+90*T1+298*C1+45*T1*T1-252*EP2-3*C1*C1)*D**6/720);
  const lon=lon0+(D-(1+2*T1+C1)*D**3/6+(5-2*C1+28*T1-3*C1*C1+8*EP2+24*T1*T1)*D**5/120)/Math.cos(p1);return {lat:lat/D2R,lon:lon/D2R}}
 const COLS=['ABCDEFGH','JKLMNPQR','STUVWXYZ'],ROWS='ABCDEFGHJKLMNPQRSTUV';
 function toMGRS(lat,lon,digits=5){const u=toUTM(lat,lon);if(!u)return null;const col=COLS[(u.zone-1)%3][Math.floor(u.easting/1e5)-1],row=ROWS[(Math.floor(u.northing/1e5)+(u.zone%2===0?5:0))%20];
  const p=10**(5-digits),E=String(Math.min(10**digits-1,Math.floor((u.easting%1e5+1e-3)/p))).padStart(digits,'0'),N=String(Math.min(10**digits-1,Math.floor((u.northing%1e5+1e-3)/p))).padStart(digits,'0');return u.zone+u.band+' '+col+row+' '+E+' '+N}
 // v6.5: askerî biçim "37SCA 59900-55885" (bölge+bant+100 km kare, doğu-kuzey). 2–10 rakam = 10 km…1 m hassasiyet.
 function toMGRSMil(lat,lon,digits=5){const m=toMGRS(lat,lon,digits);if(!m)return null;const p=m.split(' ');return p[0]+p[1]+' '+p[2]+'-'+p[3]}
 const BANDS='CDEFGHJKLMNPQRSTUVWX';
 function fromMGRS(text){const s=String(text||'').toUpperCase().replace(/[\s\-–—_.]/g,'');
  const m=s.match(/^(\d{1,2})([C-HJ-NP-X])([A-HJ-NP-Z])([A-HJ-NP-V])(\d{0,10})$/);if(!m||m[5].length%2)return null;
  const zone=+m[1],band=m[2],digits=m[5].length/2;if(zone<1||zone>60)return null;
  const ci=COLS[(zone-1)%3].indexOf(m[3]);if(ci<0)return null;
  const ri=ROWS.indexOf(m[4]);if(ri<0)return null;
  const size=10**(5-digits),half=digits?size/2:0;
  const e=(ci+1)*1e5+(digits?+m[5].slice(0,digits)*size:5e4)+half;
  const n100=((ri-(zone%2===0?5:0)+20)%20)*1e5+(digits?+m[5].slice(digits)*size:5e4)+half;
  const bi=BANDS.indexOf(band),latMin=-80+8*bi,latMax=band==='X'?84:latMin+8,hem=band>='N'?'N':'S';
  // 100 km satır harfi 2000 km'de bir tekrarlar: bandın alt sınırındaki kuzey değerinden büyük ilk adayı seç.
  const lon0=(zone-1)*6-180+3,base=toUTM(latMin,lon0),minN=Math.floor(base.northing/1e5)*1e5;
  let y=n100;while(y<minN)y+=2e6;
  const p=fromUTM(zone,hem,e,y);if(!(p.lat>=latMin-0.5&&p.lat<=latMax+0.5))return null;
  return {lat:p.lat,lon:p.lon,precisionM:size,zone,band,mgrs:m[1]+band+m[3]+m[4]+(digits?' '+m[5].slice(0,digits)+'-'+m[5].slice(digits):'')}}
 // Serbest koordinat girişi: "36.7166, 37.1146" · "36°43'0\"N 37°6'52\"E" · "37S 510000 4063000" · MGRS "37SCA 59900-55885"
 function parseCoord(text){const s=String(text||'').trim().replace(/,/g,' ').replace(/\s+/g,' ');
  const g=fromMGRS(text);if(g)return {lat:g.lat,lon:g.lon,mgrs:g.mgrs,precisionM:g.precisionM};
  let m=s.match(/^(-?\d+(?:\.\d+)?) (-?\d+(?:\.\d+)?)$/);if(m){const a=+m[1],b=+m[2];if(Math.abs(a)<=90&&Math.abs(b)<=180)return {lat:a,lon:b}}
  m=s.match(/^(\d{1,2})\s?([C-X])\s(\d{5,7}(?:\.\d+)?)\s(\d{6,8}(?:\.\d+)?)$/i);if(m){const z=+m[1];if(z>=1&&z<=60){const p=fromUTM(z,m[2].toUpperCase()<'N'?'S':'N',+m[3],+m[4]);return p}}
  const re=/(\d+(?:\.\d+)?)\s*[°d]\s*(?:(\d+(?:\.\d+)?)\s*['′m]\s*)?(?:(\d+(?:\.\d+)?)\s*(?:["″]|'')\s*)?([NSEWKGDB])/gi,parts=[...s.matchAll(re)];
  if(parts.length===2){const val=p=>{let x=+p[1]+(+p[2]||0)/60+(+p[3]||0)/3600;const h=p[4].toUpperCase();if('SGW B'.includes(h)&&h!==' ')x=-x;return {x,h}};const a=val(parts[0]),b=val(parts[1]);const latFirst='NSKG'.includes(a.h);const lat=latFirst?a.x:b.x,lon=latFirst?b.x:a.x;if(Math.abs(lat)<=90&&Math.abs(lon)<=180)return {lat,lon}}
  return null}

 // ---------- 7) Ölçüm ----------
 function pathLength(pts){let s=0;for(let i=1;i<pts.length;i++)s+=hav(pts[i-1],pts[i]);return s}
 function polygonArea(pts){if(pts.length<3)return 0;let a=0;for(let i=0;i<pts.length;i++){const p1=pts[i],p2=pts[(i+1)%pts.length];a+=(p2[1]-p1[1])*D2R*(2+Math.sin(p1[0]*D2R)+Math.sin(p2[0]*D2R))}return Math.abs(a*R*R/2)}

 // ---------- 8) Uydu geçişi (alt-uydu noktasının sahaya uzaklığı) ----------
 // propagate(ms) → {lat,lon,altKm} | null. Görüntüleme şeridi yarı genişliği içindeki geçişleri döndürür.
 function findPasses(propagate,site,startMs,hours=72,stepS=20,halfSwathKm=145){const out=[];let cur=null;
  for(let t=startMs;t<=startMs+hours*3600e3;t+=stepS*1000){const p=propagate(t);if(!p)continue;const d=hav([site.lat,site.lon],[p.lat,p.lon])/1000;
   if(d<=halfSwathKm){if(!cur)cur={start:t,end:t,closest:t,minKm:d,altKm:p.altKm};cur.end=t;if(d<cur.minKm){cur.minKm=d;cur.closest=t;cur.altKm=p.altKm}}else if(cur){out.push(cur);cur=null}}
  if(cur)out.push(cur);
  for(const p of out){const s=sunPosition(new Date(p.closest),site.lat,site.lon);p.sunAltitude=s.altitude;p.daylight=s.altitude>10}
  return out}

 // ---------- 9) CSV (ACLED dışa aktarımı) ----------
 function parseCSV(text){const rows=[];let row=[],f='',q=false;for(let i=0;i<text.length;i++){const c=text[i];
  if(q){if(c==='"'){if(text[i+1]==='"'){f+='"';i++}else q=false}else f+=c}
  else if(c==='"')q=true;else if(c===','){row.push(f);f=''}else if(c==='\n'){row.push(f);rows.push(row);row=[];f=''}else if(c!=='\r')f+=c}
  if(f!==''||row.length){row.push(f);rows.push(row)}return rows.filter(r=>r.length>1||r[0]!=='')}
 function acledEvents(text){const rows=parseCSV(text.replace(/^﻿/,''));if(rows.length<2)return {ok:false,error:'CSV boş'};const h=rows[0].map(x=>x.trim().toLowerCase()),ix=k=>h.indexOf(k);
  const need=['event_date','event_type','latitude','longitude'];const miss=need.filter(k=>ix(k)<0);if(miss.length)return {ok:false,error:'ACLED sütunları eksik: '+miss.join(', ')};
  const g=(r,k)=>ix(k)>=0?(r[ix(k)]||'').trim():'';const ev=[];
  for(const r of rows.slice(1)){const lat=parseFloat(g(r,'latitude')),lon=parseFloat(g(r,'longitude'));if(!Number.isFinite(lat)||!Number.isFinite(lon)||Math.abs(lat)>90||Math.abs(lon)>180)continue;
   ev.push({date:g(r,'event_date'),type:g(r,'event_type'),subType:g(r,'sub_event_type'),actor1:g(r,'actor1'),actor2:g(r,'actor2'),location:g(r,'location'),admin1:g(r,'admin1'),country:g(r,'country'),fatalities:parseInt(g(r,'fatalities'))||0,notes:g(r,'notes'),source:g(r,'source'),precision:g(r,'geo_precision'),id:g(r,'event_id_cnty'),lat,lon})}
  return {ok:true,events:ev}}

 // ---------- 10) GeoJSON / KML ----------
 const xmlEsc=s=>String(s??'').replace(/[<>&'"]/g,c=>({'<':'&lt;','>':'&gt;','&':'&amp;',"'":'&apos;','"':'&quot;'}[c]));
 function caseToGeoJSON(c){return {type:'FeatureCollection',name:c.name,features:(c.items||[]).filter(i=>Number.isFinite(i.lat)&&Number.isFinite(i.lon)).map(i=>({type:'Feature',geometry:{type:'Point',coordinates:[i.lon,i.lat]},properties:{title:i.title,type:i.type,note:i.note||'',url:i.url||'',at:i.at,sha256:i.sha256||'',source:i.source||'',archive:i.archive||''}}))}}
 function caseToKML(c){const pm=(c.items||[]).filter(i=>Number.isFinite(i.lat)&&Number.isFinite(i.lon)).map(i=>`  <Placemark><name>${xmlEsc(i.title)}</name><description>${xmlEsc([i.note,i.url,i.source,'Kayıt: '+i.at,i.sha256?'SHA256: '+i.sha256:''].filter(Boolean).join('\n'))}</description><TimeStamp><when>${xmlEsc(i.at)}</when></TimeStamp><Point><coordinates>${i.lon},${i.lat},0</coordinates></Point></Placemark>`).join('\n');
  return `<?xml version="1.0" encoding="UTF-8"?>\n<kml xmlns="http://www.opengis.net/kml/2.2"><Document><name>${xmlEsc(c.name)}</name>\n${pm}\n</Document></kml>`}
 function parseKML(text){const out=[];const re=/<Placemark[\s>][\s\S]*?<\/Placemark>/gi;for(const m of String(text).match(re)||[]){const name=(m.match(/<name>([\s\S]*?)<\/name>/i)||[])[1]||'KML noktası';const desc=(m.match(/<description>([\s\S]*?)<\/description>/i)||[])[1]||'';const co=(m.match(/<Point>[\s\S]*?<coordinates>\s*([^<]+?)\s*<\/coordinates>/i)||[])[1];if(!co)continue;const [lon,lat]=co.trim().split(/[\s,]+/).map(Number);if(Number.isFinite(lat)&&Number.isFinite(lon)&&Math.abs(lat)<=90&&Math.abs(lon)<=180)out.push({title:unx(name).trim().slice(0,200),note:unx(desc.replace(/<!\[CDATA\[|\]\]>/g,'')).trim().slice(0,5000),lat,lon})}return out}
 const unx=s=>s.replace(/&lt;/g,'<').replace(/&gt;/g,'>').replace(/&quot;/g,'"').replace(/&apos;/g,"'").replace(/&amp;/g,'&');
 function parseGeoJSONPoints(obj){const out=[];const feats=obj&&obj.type==='FeatureCollection'?obj.features:obj&&obj.type==='Feature'?[obj]:[];for(const f of feats||[]){const g=f&&f.geometry;if(!g||g.type!=='Point'||!Array.isArray(g.coordinates))continue;const [lon,lat]=g.coordinates.map(Number);if(!Number.isFinite(lat)||!Number.isFinite(lon)||Math.abs(lat)>90||Math.abs(lon)>180)continue;const p=f.properties||{};out.push({title:String(p.title||p.name||'GeoJSON noktası').slice(0,200),note:String(p.note||p.description||'').slice(0,5000),url:/^https?:\/\//.test(p.url||'')?p.url:'',lat,lon})}return out}

 // ---------- 11) Izgara kümeleme (ekran pikseli) ----------
 function gridCluster(items,toXY,cellPx=56){const g=new Map();for(const it of items){const p=toXY(it);const k=Math.floor(p.x/cellPx)+':'+Math.floor(p.y/cellPx);let c=g.get(k);if(!c){c={items:[],lat:0,lon:0};g.set(k,c)}c.items.push(it);c.lat+=it.lat;c.lon+=it.lon}
  return [...g.values()].map(c=>({items:c.items,lat:c.lat/c.items.length,lon:c.lon/c.items.length}))}

 // ---------- 12) Nokta GeoJSON (Multi)Polygon içinde mi? (delikler dahil, ışın yöntemi) ----------
 function inRing(lat,lon,ring){let inside=false;for(let i=0,j=ring.length-1;i<ring.length;j=i++){const xi=ring[i][0],yi=ring[i][1],xj=ring[j][0],yj=ring[j][1];if(((yi>lat)!==(yj>lat))&&(lon<(xj-xi)*(lat-yi)/(yj-yi||1e-12)+xi))inside=!inside}return inside}
 function pointInGeoJSON(lat,lon,g){if(!g)return false;const poly=p=>p.length&&inRing(lat,lon,p[0])&&!p.slice(1).some(h=>inRing(lat,lon,h));if(g.type==='Polygon')return poly(g.coordinates);if(g.type==='MultiPolygon')return g.coordinates.some(poly);if(g.type==='Feature')return pointInGeoJSON(lat,lon,g.geometry);if(g.type==='FeatureCollection')return g.features.some(f=>pointInGeoJSON(lat,lon,f));return false}

 return {gridCluster,pointInGeoJSON,hav,gpsQuality,gpsGrid,squawkAlerts,sunPosition,shadow,shadowTimes,parseExif,viewshed,terrarium,toDMS,toUTM,fromUTM,toMGRS,toMGRSMil,fromMGRS,parseCoord,pathLength,polygonArea,findPasses,parseCSV,acledEvents,caseToGeoJSON,caseToKML,parseKML,parseGeoJSONPoints,xmlEsc};
})();
if(typeof module!=='undefined')module.exports=OsintCore;
