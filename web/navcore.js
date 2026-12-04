// OSINT Atlas TR v6 — NavCore: DOM'dan bağımsız navigasyon geometrisi (Node ile test edilir).
const NavCore=(()=>{
 const D2R=Math.PI/180,R=6371008.8;
 const meters=(a,b)=>{const dp=(b[0]-a[0])*D2R,dl=(b[1]-a[1])*D2R,x=Math.sin(dp/2)**2+Math.cos(a[0]*D2R)*Math.cos(b[0]*D2R)*Math.sin(dl/2)**2;return 2*R*Math.asin(Math.min(1,Math.sqrt(x)))};
 const toLatLon=c=>(c||[]).filter(v=>Array.isArray(v)&&v.length>=2&&Number.isFinite(+v[0])&&Number.isFinite(+v[1])).map(v=>[+v[1],+v[0]]);
 function cumulative(pts){const c=[0];for(let i=1;i<pts.length;i++)c.push(c[i-1]+meters(pts[i-1],pts[i]));return c}
 // Yerel düzlemde nokta–doğru parçası izdüşümü (metre).
 function projSeg(pos,a,b){const k=Math.cos(pos[0]*D2R)*111320,m=110540,ax=(a[1]-pos[1])*k,ay=(a[0]-pos[0])*m,bx=(b[1]-pos[1])*k,by=(b[0]-pos[0])*m,dx=bx-ax,dy=by-ay,L=dx*dx+dy*dy;let t=L?-(ax*dx+ay*dy)/L:0;t=Math.max(0,Math.min(1,t));return {d:Math.hypot(ax+t*dx,ay+t*dy),t,point:[a[0]+(b[0]-a[0])*t,a[1]+(b[1]-a[1])*t]}}
 // Konumu rota çizgisine izdüşür: sapma (m), rota boyunca konum (m), rotaya eşlenmiş nokta.
 function project(pos,model,hint){const pts=model.pts,cum=model.cum;let lo=0,hi=pts.length-1;const windowed=Number.isInteger(hint)&&hint>=0;if(windowed){lo=Math.max(0,hint-300);hi=Math.min(pts.length-1,hint+600)}
  let best={dist:Infinity,idx:lo,t:0,point:pts[lo]};for(let i=lo;i<hi;i++){const r=projSeg(pos,pts[i],pts[i+1]);if(r.d<best.dist)best={dist:r.d,idx:i,t:r.t,point:r.point}}
  if(windowed&&best.dist>500&&(lo>0||hi<pts.length-1))return project(pos,model);
  best.along=cum[best.idx]+(cum[best.idx+1]-cum[best.idx])*best.t;return best}
 function buildModel(route){const pts=toLatLon(route&&route.geometry&&route.geometry.coordinates);if(pts.length<2)return null;const cum=cumulative(pts),total=cum[cum.length-1];
  const steps=(route.legs||[]).flatMap(l=>l.steps||[]);const stepAlong=[];let hint=0;
  for(const s of steps){const loc=s.maneuver&&s.maneuver.location,prev=stepAlong.length?stepAlong[stepAlong.length-1]:0;if(!Array.isArray(loc)){stepAlong.push(prev);continue}const p=project([loc[1],loc[0]],{pts,cum},hint);hint=p.idx;stepAlong.push(Math.max(p.along,prev))}
  return {pts,cum,total,steps,stepAlong,duration:Number(route.duration)||0,distance:Number(route.distance)||total}}
 function nextManeuver(model,along){const s=model.steps,a=model.stepAlong;for(let i=0;i<s.length;i++){if(a[i]>along+10&&(s[i].maneuver||{}).type!=='depart')return {i,step:s[i],dist:a[i]-along,then:s[i+1]||null,thenDist:s[i+1]?a[i+1]-a[i]:null}}return null}
 function stepAt(model,along){let idx=0;for(let i=0;i<model.steps.length;i++){if(model.stepAlong[i]<=along+1)idx=i;else break}return model.steps[idx]}
 function roadName(step){if(!step)return 'Yol adı yok';const n=String(step.name||'').trim(),r=String(step.ref||'').trim();return n&&r&&n!==r?n+' ('+r+')':n||r||'Adsız yol'}
 const MOD={'left':'sola','slight left':'hafif sola','sharp left':'keskin sola','right':'sağa','slight right':'hafif sağa','sharp right':'keskin sağa','straight':'düz','uturn':'geri'};
 const cap=s=>s.charAt(0).toLocaleUpperCase('tr-TR')+s.slice(1);
 function turnText(step){if(!step)return 'Varış noktasına ilerle';const v=step.maneuver||{},road=roadName(step),mod=v.modifier||'',dir=MOD[mod]||'ileri',dest=String(step.destinations||'').trim();
  let t;switch(v.type){
   case 'depart':t=road+' üzerinden yola çık';break;
   case 'arrive':t='Varış noktasına ulaştın'+(mod.includes('left')?' (hedef solda)':mod.includes('right')?' (hedef sağda)':'');break;
   case 'turn':t=mod==='uturn'?'U dönüşü yap · '+road:mod==='straight'?'Düz devam et · '+road:dir+' dön · '+road;break;
   case 'new name':t=road+' olarak devam et';break;
   case 'continue':t=mod==='straight'||!mod?road+' üzerinden düz devam et':mod==='uturn'?'U dönüşü yap · '+road:dir+' devam et · '+road;break;
   case 'merge':t=road+' yoluna '+(mod&&mod!=='straight'?dir+' ':'')+'katıl';break;
   case 'on ramp':t=(mod&&mod!=='straight'?dir+' ':'')+'bağlantı yoluna gir · '+(dest||road);break;
   case 'off ramp':t=(mod&&mod!=='straight'?dir+' ':'')+'çıkışı kullan · '+(dest||road);break;
   case 'fork':t='Ayrımda '+dir+' kal · '+road;break;
   case 'end of road':t='Yol sonunda '+dir+' dön · '+road;break;
   case 'roundabout':case 'rotary':t=(step.rotary_name?step.rotary_name+' ':'')+(v.exit?'dönel kavşakta '+v.exit+'. çıkıştan çık':'dönel kavşaktan geç')+' · '+road;break;
   case 'roundabout turn':t='Kavşakta '+dir+' dön · '+road;break;
   case 'exit roundabout':case 'exit rotary':t='Kavşaktan çık · '+road;break;
   default:t=road+' üzerinden '+(mod&&mod!=='straight'?dir+' ':'')+'devam et'}
  return cap(t)}
 // Douglas–Peucker (metre toleransı); uç noktalar korunur.
 function simplify(pts,tol){if(pts.length<3)return pts.slice();const keep=new Uint8Array(pts.length);keep[0]=keep[pts.length-1]=1;const st=[[0,pts.length-1]];
  while(st.length){const [a,b]=st.pop();let md=-1,mi=-1;for(let i=a+1;i<b;i++){const d=projSeg(pts[i],pts[a],pts[b]).d;if(d>md){md=d;mi=i}}if(md>tol){keep[mi]=1;st.push([a,mi],[mi,b])}}
  return pts.filter((_,i)=>keep[i])}
 // Overpass için parçalara böl: parça başına ≤maxPts nokta, ≤maxM uzunluk, noktalar arası ≤2500 m (gerekirse ara nokta eklenir).
 function chunks(pts,maxPts=40,maxM=12000){const dense=[pts[0]];for(let i=1;i<pts.length;i++){const d=meters(pts[i-1],pts[i]),n=Math.ceil(d/2500);for(let k=1;k<n;k++)dense.push([pts[i-1][0]+(pts[i][0]-pts[i-1][0])*k/n,pts[i-1][1]+(pts[i][1]-pts[i-1][1])*k/n]);dense.push(pts[i])}
  const cum=cumulative(dense),out=[];let s=0;
  for(let i=1;i<dense.length;i++){const len=cum[i]-cum[s],cnt=i-s+1;if(cnt>=maxPts||len>=maxM||i===dense.length-1){out.push({points:dense.slice(s,i+1),startM:cum[s],endM:cum[i]});s=i}}
  return out}
 function bearing(a,b){const y=Math.sin((b[1]-a[1])*D2R)*Math.cos(b[0]*D2R),x=Math.cos(a[0]*D2R)*Math.sin(b[0]*D2R)-Math.sin(a[0]*D2R)*Math.cos(b[0]*D2R)*Math.cos((b[1]-a[1])*D2R);return (Math.atan2(y,x)/D2R+360)%360}
 function bearingAt(model,idx){const i=Math.max(0,Math.min(model.pts.length-2,idx|0));return bearing(model.pts[i],model.pts[i+1])}
 const CARD={N:0,NNE:22.5,NE:45,ENE:67.5,E:90,ESE:112.5,SE:135,SSE:157.5,S:180,SSW:202.5,SW:225,WSW:247.5,W:270,WNW:292.5,NW:315,NNW:337.5};
 // OSM kamera yön etiketi ile seyir yönünü karşılaştırır. Etiketin anlamı (kameranın baktığı yön /
 // denetlenen trafik yönü) kayıttan kayda değişebildiği için kesin eşleşme iddia edilmez.
 function directionMatch(tag,routeBearing){if(tag==null||String(tag).trim()==='')return {code:'unknown',text:'Yön kaydı yok'};const t=String(tag).trim().toUpperCase();
  if(t==='FORWARD'||t==='BACKWARD')return {code:'way_relative',text:'Yön OSM yol çizim yönüne göre ('+t.toLowerCase()+'); seyir yönüyle eşleşme doğrulanamadı'};
  if(t==='BOTH')return {code:'both',text:'Her iki yön için kayıtlı'};
  let deg=Number(t.split(/[;]/)[0]);if(!Number.isFinite(deg))deg=CARD[t];if(!Number.isFinite(deg))return {code:'unknown',text:'Yön kaydı çözümlenemedi ('+tag+')'};
  let diff=Math.abs(((deg-routeBearing)%360+540)%360-180);diff=Math.round(diff);
  const code=diff<=60?'aligned':diff>=120?'opposed':'cross';
  return {code,diff,text:'Kayıtlı yön '+Math.round(deg)+'°, seyir yönün '+Math.round(routeBearing)+'° (fark '+diff+'°) — '+({aligned:'aynı doğrultu',opposed:'ters doğrultu',cross:'çapraz'}[code])+'; etiket anlamı kayda göre değişebilir'}}
 function accuracyClass(acc){if(!Number.isFinite(acc)||acc<=0)return {level:'unknown',text:'Doğruluk bilgisi yok'};if(acc<=20)return {level:'gps',text:'Yüksek (GPS düzeyi, ±'+Math.round(acc)+' m)'};if(acc<=100)return {level:'good',text:'İyi (±'+Math.round(acc)+' m)'};if(acc<=1000)return {level:'coarse',text:'Kaba (±'+Math.round(acc)+' m) — büyük olasılıkla Wi‑Fi/ağ konumu; dönüş bilgisi gecikebilir'};return {level:'bad',text:'Çok kaba (±'+(acc/1000).toLocaleString('tr-TR',{maximumFractionDigits:1})+' km) — IP/ağ tahmini; navigasyon için güvenilmez'}}
 // TomTom kesit geometrisinden yalnız seçili rotaya ≤maxDev m yakın ve örnek noktaya ≤maxFromSample m mesafedeki parçaları bırakır.
 function clipToRoute(seg,model,sampleAlong,maxDev=60,maxFromSample=1500){const pieces=[];let cur=[],hint;for(const p of seg){const pr=project(p,model,hint);hint=pr.idx;if(pr.dist<=maxDev&&Math.abs(pr.along-sampleAlong)<=maxFromSample)cur.push(p);else{if(cur.length>1)pieces.push(cur);cur=[]}}if(cur.length>1)pieces.push(cur);return pieces}
 function pointAt(model,along){const c=model.cum;let i=1;while(i<c.length-1&&c[i]<along)i++;const seg=c[i]-c[i-1],f=seg?Math.max(0,Math.min(1,(along-c[i-1])/seg)):0,a=model.pts[i-1],b=model.pts[i];return {point:[a[0]+(b[0]-a[0])*f,a[1]+(b[1]-a[1])*f],idx:i-1}}
 function fmtDist(m){return m>=1000?(m/1000).toLocaleString('tr-TR',{maximumFractionDigits:1})+' km':Math.max(0,Math.round(m/10)*10)+' m'}
 return {meters,toLatLon,cumulative,project,buildModel,nextManeuver,stepAt,roadName,turnText,simplify,chunks,bearing,bearingAt,directionMatch,accuracyClass,clipToRoute,pointAt,fmtDist};
})();
if(typeof module!=='undefined')module.exports=NavCore;
