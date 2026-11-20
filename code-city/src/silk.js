/* 绢本 overlay：程序生成绢丝纹理 + 旧气晕染，multiply 叠于全页（含 UI），pointer-events  none */
(function(){
"use strict";
var c=document.createElement('canvas');c.width=512;c.height=512;
var g=c.getContext('2d');
g.fillStyle='#d8c49c';g.fillRect(0,0,512,512);
var s=42;function rnd(){s=(s*16807)%2147483647;return s/2147483647}
var i,x,y,l;
for(i=0;i<1100;i++){ /* 绢丝经纬 */
  x=rnd()*512;y=rnd()*512;l=6+rnd()*46;
  g.strokeStyle=rnd()<0.5?'rgba(120,100,70,0.055)':'rgba(255,246,222,0.05)';
  g.lineWidth=0.7;
  g.beginPath();
  if(rnd()<0.6){g.moveTo(x,y);g.lineTo(x+l,y+(rnd()-0.5)*1.2)}
  else{g.moveTo(x,y);g.lineTo(x+(rnd()-0.5)*1.2,y+l)}
  g.stroke();
}
for(i=0;i<300;i++){ /* 斑点旧气 */
  g.fillStyle='rgba(110,90,60,'+(0.02+rnd()*0.05).toFixed(3)+')';
  g.beginPath();g.arc(rnd()*512,rnd()*512,0.4+rnd()*1.5,0,7);g.fill();
}
for(i=0;i<8;i++){ /* 水渍晕 */
  x=rnd()*512;y=rnd()*512;var r=30+rnd()*80;
  var gr=g.createRadialGradient(x,y,0,x,y,r);
  gr.addColorStop(0,'rgba(140,115,75,0.07)');gr.addColorStop(1,'rgba(140,115,75,0)');
  g.fillStyle=gr;g.fillRect(x-r,y-r,r*2,r*2);
}
var url=c.toDataURL();
window.silkOverlay=function(z){
  var d=document.createElement('div');
  d.style.cssText='position:fixed;inset:0;pointer-events:none;z-index:'+z+
    ';background-image:url('+url+');background-size:512px 512px;mix-blend-mode:multiply;opacity:.42';
  var v=document.createElement('div');
  v.style.cssText='position:fixed;inset:0;pointer-events:none;z-index:'+z+
    ';background:radial-gradient(ellipse at 50% 45%, rgba(0,0,0,0) 55%, rgba(90,70,40,.20) 100%);mix-blend-mode:multiply';
  document.body.appendChild(d);document.body.appendChild(v);
};
})();