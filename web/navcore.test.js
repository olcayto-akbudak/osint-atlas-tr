// node web/navcore.test.js  — NavCore birim testleri (gerçek OSRM Gaziantep→Kilis yanıtı dahil)
const assert=require('assert'),fs=require('fs'),path=require('path');
const NC=require('./navcore.js');
let pass=0;const t=(name,fn)=>{try{fn();pass++;console.log('PASS',name)}catch(e){console.log('FAIL',name,'\n ',e.message);process.exitCode=1}};

// Sentetik L rota: kuzeye 2 km, sonra doğuya 2 km
const route={distance:4000,duration:300,geometry:{coordinates:[[37,37],[37,37.009],[37,37.018],[37.0225,37.018]]},
 legs:[{steps:[{distance:2000,name:'Kuzey Cd.',maneuver:{type:'depart',location:[37,37]}},{distance:2000,name:'Doğu Blv.',ref:'D850',maneuver:{type:'turn',modifier:'right',location:[37,37.018]}},{distance:0,name:'Doğu Blv.',maneuver:{type:'arrive',location:[37.0225,37.018]}}]}]};
const m=NC.buildModel(route);

t('model uzunluğu ve adım konumları',()=>{assert(Math.abs(m.total-4000)<60,m.total);assert(Math.abs(m.stepAlong[1]-2000)<40);assert(m.stepAlong[2]>=m.stepAlong[1])});
t('izdüşüm: rotadan 30 m sapma',()=>{const p=NC.project([37.009,37.0003],m);assert(Math.abs(p.dist-27)<6,p.dist);assert(Math.abs(p.along-1000)<30,p.along)});
t('yaklaşan manevra ve ardından',()=>{const n=NC.nextManeuver(m,1500);assert.strictEqual(n.step.maneuver.type,'turn');assert(Math.abs(n.dist-500)<40);assert.strictEqual(n.then.maneuver.type,'arrive')});
t('Türkçe manevra metinleri',()=>{
 assert.strictEqual(NC.turnText(route.legs[0].steps[1]),'Sağa dön · Doğu Blv. (D850)');
 assert.match(NC.turnText({maneuver:{type:'roundabout',exit:2},name:'Atatürk Cd.'}),/2\. çıkıştan çık/);
 assert.match(NC.turnText({maneuver:{type:'off ramp',modifier:'slight right'},destinations:'Kilis'}),/^Hafif sağa çıkışı kullan · Kilis/);
 assert.match(NC.turnText({maneuver:{type:'arrive',modifier:'left'}}),/hedef solda/);
 assert.match(NC.turnText({maneuver:{type:'new name'},name:'',ref:''}),/Adsız yol/);
});
t('doğruluk sınıfları',()=>{assert.strictEqual(NC.accuracyClass(8).level,'gps');assert.strictEqual(NC.accuracyClass(450).level,'coarse');assert.strictEqual(NC.accuracyClass(5000).level,'bad');assert.strictEqual(NC.accuracyClass(undefined).level,'unknown')});
t('kamera yön karşılaştırması',()=>{assert.strictEqual(NC.directionMatch('10',0).code,'aligned');assert.strictEqual(NC.directionMatch('S',0).code,'opposed');assert.strictEqual(NC.directionMatch('forward',0).code,'way_relative');assert.strictEqual(NC.directionMatch('',0).code,'unknown')});
t('TomTom kırpma: rotadan uzak kısım çizilmez',()=>{
 // ilk iki nokta rota üzerinde, sonrakiler 300 m doğuda (başka yol)
 const seg=[[37.004,37],[37.008,37],[37.008,37.0035],[37.012,37.0035]];
 const pieces=NC.clipToRoute(seg,m,700,60,1500);assert.strictEqual(pieces.length,1);assert.strictEqual(pieces[0].length,2);
 assert.strictEqual(NC.clipToRoute(seg,m,3900,60,1500).length,0,'örnek noktadan uzak geometri atılmalı');
});

// Gerçek OSRM yanıtı (14.11.2026, Gaziantep → Kilis)
const fx=JSON.parse(fs.readFileSync(path.join(__dirname,'..','testdata','osrm_gaziantep_kilis.json'),'utf8'));
const real=NC.buildModel(fx.routes[0]);
t('gerçek rota: geometri uzunluğu OSRM mesafesiyle tutarlı',()=>{assert(Math.abs(real.total-fx.routes[0].distance)/fx.routes[0].distance<0.01,real.total+' / '+fx.routes[0].distance)});
t('gerçek rota: uçlar Gaziantep ve Kilis merkezine yakın',()=>{assert(NC.meters(real.pts[0],[37.0628,37.3793])<500);assert(NC.meters(real.pts.at(-1),[36.7166,37.1146])<500)});
t('gerçek rota: adım konumları artan sırada ve son adım varış',()=>{for(let i=1;i<real.stepAlong.length;i++)assert(real.stepAlong[i]>=real.stepAlong[i-1]);assert.strictEqual(real.steps.at(-1).maneuver.type,'arrive');assert(Math.abs(real.stepAlong.at(-1)-real.total)<100)});
t('gerçek rota: Overpass parçaları yol geometrisini izler',()=>{const parts=NC.chunks(NC.simplify(real.pts,12),40,12000);assert(parts.length>=5,parts.length);
 for(const p of parts){assert(p.points.length<=40);for(let i=1;i<p.points.length;i++)assert(NC.meters(p.points[i-1],p.points[i])<=2600)}
 assert.strictEqual(parts[0].startM,0);assert(Math.abs(parts.at(-1).endM-real.total)/real.total<0.02);
 // sadeleştirilmiş noktalar gerçek geometriden ≤12 m sapar
 for(const p of parts)for(const q of p.points)assert(NC.project(q,real).dist<=13)});
t('gerçek rota: Osmaniye civarından geçmez',()=>{for(const q of real.pts)assert(NC.meters(q,[37.0742,36.2464])>40000)});
console.log(`\n${pass} test geçti`+(process.exitCode?' — HATA VAR':''));
