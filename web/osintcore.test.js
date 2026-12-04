// node web/osintcore.test.js — OsintCore birim testleri
const assert=require('assert');const O=require('./osintcore.js');
let pass=0;const t=(name,fn)=>{try{fn();pass++;console.log('PASS',name)}catch(e){console.log('FAIL',name,'\n ',e.stack.split('\n').slice(0,3).join('\n  '));process.exitCode=1}};
const near=(a,b,tol,msg)=>assert(Math.abs(a-b)<=tol,(msg||'')+` ${a} ≉ ${b} (±${tol})`);

t('GPS kalitesi: düşük NACp/NIC kötü; MLAT/yer/bayat sayılmaz',()=>{
 assert.strictEqual(O.gpsQuality({lat:37,lon:37,nic:8,nac_p:10,seen_pos:1}).bad,false);
 assert.strictEqual(O.gpsQuality({lat:37,lon:37,nic:0,nac_p:0,seen_pos:1}).bad,true);
 assert.strictEqual(O.gpsQuality({lat:37,lon:37,nic:8,nac_p:10,gpsOkBefore:123}).bad,true);
 assert.strictEqual(O.gpsQuality({lat:37,lon:37,nic:0,nac_p:0,alt_baro:'ground'}),null);
 assert.strictEqual(O.gpsQuality({lat:37,lon:37,nic:0,nac_p:0,seen_pos:300}),null);
 assert.strictEqual(O.gpsQuality({lat:37,lon:37,mlat:['lat']}),null);
});
t('GPS ızgarası: oran, uçak bazında sayım ve yetersiz örnek',()=>{
 const s=[];for(let i=0;i<10;i++)s.push({hex:'a'+i,lat:36.6,lon:36.6,nic:i<3?0:8,nac_p:i<3?0:10});
 s.push({hex:'a0',lat:36.61,lon:36.61,nic:0,nac_p:0}); // aynı uçak ikinci örnek
 s.push({hex:'z',lat:40.1,lon:30.1,nic:8,nac_p:10});
 const g=O.gpsGrid(s,0.5);const c=g.find(x=>x.s===36.5);assert.strictEqual(c.total,10);assert.strictEqual(c.bad,3);assert.strictEqual(c.level,'yüksek');
 assert.strictEqual(g.find(x=>x.s===40).level,'yetersiz');
});
t('Acil durum kodları',()=>{const a=O.squawkAlerts([{hex:'1',squawk:'7700'},{hex:'2',squawk:'1200',emergency:'none'},{hex:'3',squawk:'2000',emergency:'minfuel'},{hex:'4',squawk:'7500'}]);
 assert.deepStrictEqual(a.map(x=>x.hex),['1','3','4']);assert.match(a[2].labels[0],/kaçırma/)});
t('Güneş: Ankara yaz gündönümü öğle ~73,5° ve güney',()=>{
 // Ankara 39,925 K 32,837 D; yerel güneş öğlesi ≈ 09:52 UTC
 let best={altitude:-99};for(let m=0;m<240;m++){const p=O.sunPosition(new Date(Date.UTC(2026,5,21,8,0)+m*6e4),39.925,32.837);if(p.altitude>best.altitude)best=p}
 near(best.altitude,73.5,0.6,'öğle yüksekliği');near(best.azimuth,180,2,'öğle azimutu');
});
t('Güneş: ekinoks ekvator öğle ~90°, gece negatif',()=>{
 let m=-99;for(let i=0;i<120;i++){const p=O.sunPosition(new Date(Date.UTC(2026,2,20,11,0)+i*6e4),0,0);m=Math.max(m,p.altitude)}near(m,90,1.2);
 assert(O.sunPosition(new Date(Date.UTC(2026,2,20,0,0)),0,0).altitude<0);assert(O.shadow(new Date(Date.UTC(2026,2,20,0,0)),0,0).night);
});
t('Gölge: yön güneşin tersi, boy/gölge oranı',()=>{const s=O.shadow(new Date(Date.UTC(2026,5,21,7,0)),39.925,32.837,10);near((s.azimuth+180)%360,s.shadowAzimuth,1e-9);near(s.shadowLength,10/Math.tan(s.altitude*Math.PI/180),1e-9);assert(s.azimuth>60&&s.azimuth<130,'sabah güneş doğuda')});
t('Gölgeden saat bulma: hesaplanan an aralığın içinde',()=>{const day=Date.UTC(2026,5,21),target=day+7*3600e3;const s=O.shadow(new Date(target),39.925,32.837);
 const r=O.shadowTimes(day,39.925,32.837,s.shadowAzimuth,2,s.ratio,0.05);assert(r.length>=1);assert(r.some(x=>x.start<=target&&x.end>=target),'aralık hedefi içermeli');
 assert(r.every(x=>x.end-x.start<3*3600e3),'oran filtresi aralığı daraltmalı')});

// Sentetik EXIF (büyük-endian TIFF): Make, Model, DateTimeOriginal, GPS 36°43'0"N 37°6'52.56"E, irtifa 700 m
function buildJpegWithExif(){const b=[];const u16=v=>b.push(v>>8&255,v&255),u32=v=>b.push(v>>>24&255,v>>>16&255,v>>>8&255,v&255);
 const tiff=[];const T={u16:v=>tiff.push(v>>8&255,v&255),u32:v=>tiff.push(v>>>24&255,v>>>16&255,v>>>8&255,v&255)};
 const data=[];let dataOff=0;const put=(bytes)=>{const o=dataOff;data.push(...bytes);dataOff+=bytes.length;return o};
 const str=s=>[...Buffer.from(s+'\0','latin1')];const rat=(n,d)=>[n>>>24&255,n>>>16&255,n>>>8&255,n&255,d>>>24&255,d>>>16&255,d>>>8&255,d&255];
 // yerleşim: başlık(8) + IFD0(2+4*12+4=54) + EXIF(2+12+4=18) + GPS(2+6*12+4=78) + veri
 const ifd0=8,exif=ifd0+54,gps=exif+18,base=gps+78;
 const make=put(str('TestCam')),model=put(str('X1')),dto=put(str('2026:11:14 10:20:30')),lat=put([...rat(36,1),...rat(43,1),...rat(0,1)]),lon=put([...rat(37,1),...rat(6,1),...rat(5256,100)]),alt=put(rat(700,1));
 T.u16(0x4D4D);T.u16(42);T.u32(ifd0);
 const ent=(tag,type,cnt,val)=>{T.u16(tag);T.u16(type);T.u32(cnt);T.u32(val)};
 T.u16(4);ent(0x010F,2,8,base+make);ent(0x0110,2,3,(('X'.charCodeAt(0)<<24)|('1'.charCodeAt(0)<<16))>>>0);ent(0x8769,4,1,exif);ent(0x8825,4,1,gps);T.u32(0);
 T.u16(1);ent(0x9003,2,20,base+dto);T.u32(0);
 T.u16(6);ent(1,2,2,('N'.charCodeAt(0)<<24)>>>0);ent(2,5,3,base+lat);ent(3,2,2,('E'.charCodeAt(0)<<24)>>>0);ent(4,5,3,base+lon);ent(5,1,1,0);ent(6,5,1,base+alt);T.u32(0);
 const app1=[...Buffer.from('Exif\0\0','latin1'),...tiff,...data];
 u16(0xFFD8);u16(0xFFE1);u16(app1.length+2);b.push(...app1);u16(0xFFD9);return new Uint8Array(b).buffer}
t('EXIF: GPS, tarih, kamera',()=>{const x=O.parseExif(buildJpegWithExif());assert(x.ok,x.error);assert.strictEqual(x.make,'TestCam');assert.strictEqual(x.model,'X1');assert.strictEqual(x.dateTimeOriginal,'2026:11:14 10:20:30');
 near(x.gps.lat,36+43/60,1e-9);near(x.gps.lon,37+6/60+52.56/3600,1e-9);assert.strictEqual(x.gps.alt,700)});
t('EXIF: JPEG olmayan ve EXIF\'siz dosya açık hata',()=>{assert.match(O.parseExif(new Uint8Array([0x89,0x50,0x4e,0x47]).buffer).error,/JPEG değil/);assert.match(O.parseExif(new Uint8Array([0xFF,0xD8,0xFF,0xDA,0,2]).buffer).error,/EXIF bölümü yok/)});

t('Görüş alanı: düz arazide hepsi görünür',()=>{const v=O.viewshed(()=>100,{lat:37,lon:37},{radiusM:2000,stepM:50,grid:41});assert(v.ok);assert(v.visibleRatio>0.99,v.visibleRatio)});
t('Görüş alanı: duvarın arkası görünmez',()=>{const wallLat=37+500/110540;const sampler=(lat,lon)=>lat>wallLat&&lat<wallLat+60/110540?200:100;
 const v=O.viewshed(sampler,{lat:37,lon:37},{radiusM:2000,stepM:20,grid:41,observerH:2,targetH:2});const half=20,cell=2000/20;
 const north=v.vis[(half-Math.round(1500/cell))*41+half],south=v.vis[(half+Math.round(1500/cell))*41+half];assert.strictEqual(north,0,'kuzeyde duvar arkası gizli');assert.strictEqual(south,1,'güney açık')});
t('Terrarium çözümü',()=>{assert.strictEqual(O.terrarium(128,0,0),0);assert.strictEqual(O.terrarium(131,232,0),1000)});

t('UTM: ekvator merkez meridyen ve gidiş-dönüş',()=>{const u=O.toUTM(0,3);assert.strictEqual(u.zone,31);near(u.easting,500000,0.01);near(u.northing,0,0.01);
 for(const [la,lo] of [[36.7166,37.1146],[41.0082,28.9784],[39.925,32.837],[-33.9,18.4],[60,10]]){const v=O.toUTM(la,lo),b=O.fromUTM(v.zone,v.hemisphere,v.easting,v.northing);near(b.lat,la,1e-6);near(b.lon,lo,1e-6)}
 assert.strictEqual(O.toUTM(36.7166,37.1146).zone,37);assert.strictEqual(O.toUTM(41.0082,28.9784).zone,35)});
t('MGRS: ekvator 31N EA ve biçim',()=>{assert.strictEqual(O.toMGRS(0,3),'31N EA 00000 00000');assert.match(O.toMGRS(36.7166,37.1146),/^37S [A-Z]{2} \d{5} \d{5}$/);assert.match(O.toMGRS(36.7166,37.1146,3),/^37S [A-Z]{2} \d{3} \d{3}$/)});
t('Koordinat çözümleme: ondalık, DMS (TR ve EN), UTM',()=>{assert.deepStrictEqual(O.parseCoord('36.7166, 37.1146'),{lat:36.7166,lon:37.1146});
 const d=O.parseCoord(`36°43'0"N 37°6'52.56"E`);near(d.lat,36.716667,1e-5);near(d.lon,37.1146,1e-4);
 const k=O.parseCoord(`36°43'0"K 37°6'52.56"D`);near(k.lat,36.716667,1e-5);const g=O.parseCoord(`33°54'0"G 18°24'0"D`);assert(g.lat<0);
 const u=O.toUTM(36.7166,37.1146),p=O.parseCoord(`37S ${u.easting.toFixed(1)} ${u.northing.toFixed(1)}`);near(p.lat,36.7166,1e-5);near(p.lon,37.1146,1e-5);assert.strictEqual(O.parseCoord('abc'),null)});
t('DMS biçimi',()=>{assert.strictEqual(O.toDMS(36.716667,true),`36°43'00.00"K`);assert.strictEqual(O.toDMS(-18.4,false),`18°24'00.00"B`)});
t('Ölçüm: uzunluk ve 1°×1° alan',()=>{near(O.pathLength([[0,0],[0,1]])/1000,111.19,0.1);near(O.polygonArea([[0,0],[0,1],[1,1],[1,0]])/1e6,12364,40)});

t('Uydu geçişi: sahte kuzey-güney yörüngesi sahadan geçer',()=>{const site={lat:37,lon:37};const prop=ms=>{const ph=((ms/1000)%6000)/6000;return {lat:-80+160*ph,lon:37.5,altKm:786}};
 const p=O.findPasses(prop,site,Date.UTC(2026,5,21,8),3,10,145);assert(p.length>=1);near(p[0].minKm,44.4,1.5);assert('daylight' in p[0])});
t('ACLED CSV: tırnaklı alanlar ve eksik sütun hatası',()=>{const csv='event_id_cnty,event_date,event_type,sub_event_type,actor1,latitude,longitude,location,fatalities,notes\nSYR1,2026-11-10,Explosions/Remote violence,Shelling,"Ordu, X",36.6,37.0,"Azez",2,"Not ""alıntı"""\nBAD,2026-11-10,Battles,,,abc,1,,,\n';
 const r=O.acledEvents(csv);assert(r.ok);assert.strictEqual(r.events.length,1);assert.strictEqual(r.events[0].actor1,'Ordu, X');assert.strictEqual(r.events[0].notes,'Not "alıntı"');
 assert.match(O.acledEvents('a,b\n1,2').error,/eksik/)});
t('KML/GeoJSON dışa ve içe aktarma gidiş-dönüş',()=>{const c={name:'Test <Vaka>',items:[{title:'Nokta & 1',note:'not',lat:36.7,lon:37.1,at:'2026-11-14T00:00:00Z',sha256:'ab'},{title:'Konumsuz not',at:'x'}]};
 const k=O.caseToKML(c);assert(k.includes('Test &lt;Vaka&gt;'));const back=O.parseKML(k);assert.strictEqual(back.length,1);assert.strictEqual(back[0].title,'Nokta & 1');near(back[0].lat,36.7,1e-9);
 const gj=O.caseToGeoJSON(c);assert.strictEqual(gj.features.length,1);const gb=O.parseGeoJSONPoints(JSON.parse(JSON.stringify(gj)));assert.strictEqual(gb[0].title,'Nokta & 1')});
t('Izgara kümeleme: yakın noktalar birleşir, uzaklar ayrı',()=>{const pts=[{lat:1,lon:1,x:10,y:10},{lat:2,lon:2,x:20,y:15},{lat:3,lon:3,x:200,y:200}];const g=O.gridCluster(pts,p=>({x:p.x,y:p.y}),56);assert.strictEqual(g.length,2);const big=g.find(c=>c.items.length===2);assert(big);near(big.lat,1.5,1e-9)});
t('Nokta–çokgen: iç, dış, delik ve MultiPolygon',()=>{const sq=[[[0,0],[10,0],[10,10],[0,10],[0,0]],[[4,4],[6,4],[6,6],[4,6],[4,4]]];const g={type:'Polygon',coordinates:sq};
 assert(O.pointInGeoJSON(2,2,g));assert(!O.pointInGeoJSON(5,5,g),'delik');assert(!O.pointInGeoJSON(11,5,g));
 const mp={type:'MultiPolygon',coordinates:[sq,[[[20,20],[30,20],[30,30],[20,30],[20,20]]]]};assert(O.pointInGeoJSON(25,25,mp));assert(!O.pointInGeoJSON(15,15,mp))});
t('MGRS (askerî) çözümleme: örnek biçim, boşluk/tire çeşitleri, hassasiyet, gidiş-dönüş',()=>{
 const a=O.fromMGRS('37SCA 59900-55885');assert(a,'örnek çözülmedi');near(a.lat,36.64,0.05);near(a.lon,37.43,0.05);assert.strictEqual(a.precisionM,1);
 assert.strictEqual(O.toMGRSMil(a.lat,a.lon),'37SCA 59900-55885');
 for(const v of ['37S CA 59900 55885','37sca5990055885','37SCA 59900 – 55885','37S-CA-59900-55885']){const b=O.fromMGRS(v);assert(b,v);near(b.lat,a.lat,1e-9,v);near(b.lon,a.lon,1e-9,v)}
 // Bağımsız referans (Karney/Krüger serisiyle hesaplandı): 38.897676 K, 77.036548 B → UTM 18S 323390,07 4307393,06
 const w=O.fromMGRS('18SUJ2339007393');assert(O.hav([w.lat,w.lon],[38.897676,-77.036548])<1,'Washington referansı');
 // Düşük hassasiyet: 100 m kare, merkez döner
 const c=O.fromMGRS('37SCA 599-558');assert.strictEqual(c.precisionM,100);assert(O.hav([a.lat,a.lon],[c.lat,c.lon])<120);
 // Dünya geneli gidiş-dönüş (çift/tek dilim, güney yarımküre, X bandı): ≤1,5 m
 for(const [la,lo] of [[36.7166,37.1146],[41.0082,28.9784],[-33.8688,151.2093],[-54.8,-68.3],[78.22,15.65],[0.0001,3.0001],[-0.5,-78.5],[64.1,-21.9],[39.93,32.85]]){
  const m=O.toMGRSMil(la,lo);const r=O.fromMGRS(m);assert(r,m);assert(O.hav([la,lo],[r.lat,r.lon])<1.5,m+' '+O.hav([la,lo],[r.lat,r.lon]))}
 // Geçersizler: I harfi, tek sayıda rakam, bant–satır uyuşmazlığı, dilim 61, dilimsiz
 for(const v of ['37SIA 59900-55885','37SCA 5990-55885','37SCF 59900-55885','61SCA 59900-55885','SCA 59900 55885'])assert.strictEqual(O.fromMGRS(v),null,v);
 const p=O.parseCoord('37SCA 59900-55885');near(p.lat,a.lat,1e-9);assert.strictEqual(p.mgrs,'37SCA 59900-55885');
 assert.deepStrictEqual(O.parseCoord('36.7166, 37.1146'),{lat:36.7166,lon:37.1146})});
console.log(`\n${pass} test geçti`+(process.exitCode?' — HATA VAR':''));
