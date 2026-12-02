// --- single-owner BoardViewport controller & stateless BoardScroll facade ---
function vpElH(e){return e&&!e.hidden&&typeof e.offsetHeight==="number"?e.offsetHeight:0;}
function vpTop(e){return e?.getBoundingClientRect?e.getBoundingClientRect().top:null;}
function vpHas(e,a){return !!e?.hasAttribute?.(a);}

var {viewport:BoardViewport,scroll:BoardScroll}=(()=>{
var EPS=typeof VP_RESIZE_EPS==="number"?VP_RESIZE_EPS:0.5;
var F="function",N="number",U="undefined",G="GESTURING",R="READING",J="JUMPING",P="PINNED",S="SUSPENDED",M="MOUNTING",D="DETACHED",I="instant",SM="smooth",FR="free",FL="flow",GM="geometry",RY="READY",ID="IDLE";
var noop=()=>{},retF=()=>false,abs=Math.abs,mx=Math.max,mn=Math.min;
var gen=1,intent=0,lc=D,pres=FL,mode=R,col=null,bound=[],model=null;
var hCache=typeof boardHeightCache===F?boardHeightCache():new Map();
var nodes=[],nbk=new Map(),kbn=new WeakMap(),mS=0,mE=-1,mSet=new Set(),vS=0,vE=-1;
var selK=null,rdg=null,tRdg=null,lIn=null,jmp=null,pinS=null,pinRO=null,keepS=null,vpP=null,pH=new Map();
var sTop=0,lTop=0,maxH=NaN,oTop=NaN,oRaw=NaN,oAt=-Infinity,cS=false,lW=null;
var dirty=0,raf=0,iT=0,dT=0,pT=0,app=false,upD=0,dU=false,endP=false,needF=false;
var held=new Map(),keys=new Set(),pIn=new Set(),pAll=new Set(),tch=false;

const num=v=>typeof v===N&&isFinite(v),clm=(v,hi)=>mx(0,isFinite(hi)?mn(hi,v):v),
  dmOf=()=>typeof BoardViewportDOM!==U?BoardViewportDOM:null,szOf=()=>typeof anchorSized!==U?anchorSized:null,
  hidOf=()=>!!(typeof shHidden!==U&&shHidden)||!!(doc?.hidden||vpHas(doc?.documentElement,"data-animation-paused")),
  mdlOf=()=>(!model&&typeof createBoardViewportModel===F&&(model=createBoardViewportModel()),model),
  bdOf=()=>typeof region===F?region("board"):null,dead=s=>lc===D||lc==="RESET"||(s&&lc===S),
  clr=id=>(id&&clearTimeout(id),0),cRaf=()=>{if(raf&&typeof cancelAnimationFrame===F)cancelAnimationFrame(raf);raf=0;},
  cAll=()=>{cRaf();iT=clr(iT);dT=clr(dT);pT=clr(pT);},
  on=(t,evs,fn)=>{if(t?.addEventListener)evs.split(" ").forEach(ev=>{t.addEventListener(ev, fn, { passive: true });bound.push([t,ev,fn]);});},
  unbind=()=>{for(var [t,ev,f] of bound)t?.removeEventListener?.(ev,f,{passive:true});bound=[];},
  hC=()=>!!(keys.size||pIn.size||tch),cIn=()=>{keys.clear();pIn.clear();pAll.clear();tch=false;},
  pid=e=>e?.pointerId??"_",kOf=n=>kbn.get(n)||(typeof anchorId===F?anchorId(n):null),
  oOf=c=>dmOf()?.origin(c)??0,skp=n=>!n||vpHas(n,"data-max")||vpHas(n,"data-wb-offwindow"),
  iOwn=t=>{for(var p=t;p&&p!==col;p=p.parentElement)if(p.wbScrollOwner||p.classList?.contains("bc-body"))return true;return false;},
  rHld=()=>{if(!held.size)return;var fs=[...held.values()];held.clear();fs.forEach(f=>{try{f();}catch{}});},
  maxOf=ov=>{if(num(ov))return mx(0,ov);var m=mdlOf(),mh=!isNaN(maxH)?maxH:(m&&nodes.length?m.maxScroll():Infinity);return isFinite(mh)?mx(0,mh):Infinity;},
  wr=(t,beh,frc,why,raw)=>{
    lW=why||lW;var dm=dmOf();
    if(dm)dm.scroll(col,t,beh,frc);
    else if(col){if((beh===SM||frc)&&col.scrollTo)col.scrollTo({top:t,behavior:beh||I});else col.scrollTop=t;}
    if(beh!==SM){sTop=lTop=oTop=t;oRaw=raw??t;oAt=Date.now();}
  },
  endPin=()=>{pT=clr(pT);pinRO?.disconnect();pinRO=null;if(pinS){pinS.done=true;pinS=null;}if(mode===P)mode=R;},
  keyIdx=(k,m)=>((m=m||mdlOf())&&k&&m.indexByKey.has(k)?m.indexByKey.get(k):-1),
  idxOf=n=>{var i=keyIdx(kOf(n));return i>=0?i:nodes.indexOf(n);},rIdx=()=>{var i=rdg?keyIdx(rdg.key):-1;return i>=0?i:mx(0,vS);},
  cBnd=()=>{var cs=col&&typeof getComputedStyle===F?getComputedStyle(col):null;return !!(col?.clientHeight>0&&(!cs||/auto|scroll/.test(cs.overflowY)));},
  fOr=()=>{if(!upD)flush();},mIdl=()=>{if(!hC())aIdl();},act=()=>mode===G||mode===J,
  capR=(pref,off)=>{
    var oo=oOf(col),rc=typeof boardReadingCapture===F?boardReadingCapture(col,col.scrollTop,pref,num(off)?oo+off:undefined):null;
    if(rc?.primary?.inner)lIn=rc.primary.inner;
    return rc?{key:rc.primary.key,cardOffset:rc.primary.cardOffset-oo,saved:rc,orig:oo,st:col.scrollTop||0}:null;
  },
  extS=t=>{sTop=lTop=t;endPin();if(mode!==G)tRdg=null;},
  aIdl=()=>{
    iT=clr(iT);var g=gen;
    iT=setTimeout(()=>{
      iT=0;if(g!==gen||hC())return;
      if(mode===G)mode=R;rHld();if(needF)sched();
      if(typeof freeFlushScrolledOutHeld===F)freeFlushScrolledOutHeld();
      if(typeof CustomEvent===F)doc?.dispatchEvent?.(new CustomEvent("ws-board-scroll-idle"));
      try{if(window.parent!==window)window.parent.wsBoardScrollIdle?.();}catch{}
    },280);
  },
  aDed=()=>{dT=clr(dT);var g=gen;dT=setTimeout(()=>{dT=0;if(g===gen){cIn();if(act()){jmp=null;mode=R;rHld();}}},2000);},
  cNav=u=>{if(jmp?.smooth&&u)cS=true;jmp=null;endPin();if(u&&typeof anchorCancelNavigation===F)anchorCancelNavigation();if(mode===J||mode===P)mode=u?G:R;},
  onWP=e=>{var id=pid(e);pAll.add(id);if(col&&e?.target&&(e.target===col||col.contains?.(e.target)))pIn.add(id);},
  onRel=e=>{
    var t=e?.type,id=pid(e);
    if(t==="keyup")keys.delete(e.key);
    else if(t==="pointerup"||t==="pointercancel"){if(e.pointerId!=null){pIn.delete(id);pAll.delete(id);}else{pIn.clear();pAll.clear();}}
    else if(t==="touchend"||t==="touchcancel")tch=false;else cIn();
    if(!hC()&&mode===G){dT=clr(dT);aIdl();}
  };
function onIn(e){
  if(!col||dead(true))return false;
  var t=e?.type;
  if(t==="wheel"){if(e.ctrlKey||(!e.deltaY&&abs(e.deltaX||0)>0)||iOwn(e.target))return false;}
  else if(t==="keydown"){
    if(!/^(ArrowUp|ArrowDown|PageUp|PageDown|Home|End| |Spacebar)$/.test(e.key||""))return false;
    var tg=e.target,ac=doc?.activeElement;
    if(tg&&(/^(INPUT|TEXTAREA|SELECT)$/.test(tg.tagName)||tg.isContentEditable))return false;
    if(ac&&ac!==doc.body&&ac!==doc.documentElement&&ac!==col&&!col.contains?.(ac))return false;
    keys.add(e.key);aDed();
  }else if(t==="pointerdown"||t==="touchstart"){
    if(iOwn(e.target))return false;
    if(t==="pointerdown"){var id=pid(e);pIn.add(id);pAll.add(id);}else tch=true;
    aDed();
  }
  intent++;if(typeof anchorUserScroll===N)anchorUserScroll++;
  var sm=!!jmp?.smooth;oTop=oRaw=NaN;tRdg=null;if(rdg)rdg.saved=null;cNav(true);mode=G;
  if(sm)sched();mIdl();return true;
}
const onScr=()=>{
  if(!col||dead(true))return;
  dirty|=4;sched();
  if(mode===G){oTop=oRaw=NaN;mIdl();return;}
  if(jmp?.smooth||(!isNaN(oTop)&&Date.now()-oAt<=450))return;
  mode=G;mIdl();
};
const onEnd=e=>{if(!col||dead(true)||(e?.target&&e.target!==col))return;endP=true;dirty|=4;sched();};
function bind(el){
  var same=el===col&&!dead(false);
  if(!same){unbind();col=el||null;if(!col){lc=D;return null;}if(col.wbViewOwner?.off){col.wbViewOwner.off();delete col.wbViewOwner;}}
  col.wbScrollOwner=true;if(col.style)col.style.overflowAnchor="none";
  if(same)return col;
  if(dead(false))lc=M;if(mode===ID)mode=R;
  on(col,"scroll",onScr);on(col,"scrollend",onEnd);on(col,"wheel touchstart pointerdown",onIn);
  on(window,"keydown",onIn);on(window,"pointerdown",onWP);on(window,"keyup pointerup pointercancel touchend touchcancel blur",onRel);
  return col;
}
const sched=()=>{if(raf||dead(true))return;var g=gen;if(typeof requestAnimationFrame===F)raf=requestAnimationFrame(()=>{raf=0;dU=false;if(g===gen)viewport.flush();});else{dU=false;viewport.flush();}};
const recordCardSizes=(es,rg)=>{
  if(rg!==gen||dead(true)||!es)return;
  var any=false;
  for(var e of es){var t=e?.target,k=!skp(t)&&kOf(t),h=k&&(e.borderBoxSize?.[0]?.blockSize??e.contentRect?.height??0);if(h>0&&isFinite(h)){pH.set(k,{height:h,gen:rg});any=true;}}
  if(any){dirty|=2;sched();}
};
const invalidate=(fl,sync)=>{
  if(lc===S&&(fl&8)&&!hidOf()&&!vpHas(doc?.documentElement,"data-overview")){lc=M;mode=R;}
  if(!dead(true)){dirty|=fl||32;if(sync&&!upD)flush();else sched();}
};

function flush(){
  cRaf();dU=false;if(!col||dead(true)||upD>0)return;
  var g=gen,fl=dirty||32,hid=hidOf();dirty=0;
  if(cS){cS=false;wr(sTop,I,true,"cancel");if(!bdOf())return;}

  // 1. MEASURE
  var bd=bdOf(),m=mdlOf(),sz=bd?anchorSized:null;
  var vw=sz?.w||0,vh=sz?.h||0,bnd=!!sz?.bounded,pTop=sz?.padTop||0;
  if(bd&&(vpP||(((fl&41)||!sz.h)&&!hid&&col.clientHeight>0&&col.clientWidth!==0))){
    var cs=typeof getComputedStyle===F?getComputedStyle(col):null;
    bnd=cs?/auto|scroll/.test(cs.overflowY):(vpP?bnd:true);
    pTop=(cs&&parseFloat(cs.paddingTop))||(vpP?pTop:0);
    if(vpP){if(vpP.w>0)vw=vpP.w;if(vpP.h>0)vh=bnd?vpP.h:0;if(num(vpP.bar))sz.bar=vpP.bar;if(num(vpP.reply))sz.reply=vpP.reply;vpP=null;}
    else{vw=col.clientWidth;vh=bnd?col.clientHeight:0;}
  }
  var nRd=!bd||bnd||pres===FR||!!(fl&4)||!!jmp||!!pinS||!!keepS,cTop=nRd?col.scrollTop||0:sTop;
  if(fl&4){
    if(jmp?.smooth){sTop=lTop=cTop;if(abs(cTop-jmp.tT)<=2&&!jmp.key){jmp=null;dT=clr(dT);mode=R;rHld();}}
    else if(!isNaN(oTop)&&Date.now()-oAt<=450&&mode!==G){
      var dM=col.scrollHeight>col.clientHeight?col.scrollHeight-col.clientHeight:maxH,eq=x=>!isNaN(x)&&abs(cTop-x)<=1.5;
      if(eq(oTop)||(!isNaN(oRaw)&&(eq(clm(oRaw,maxH))||eq(clm(oRaw,dM))))){if(!isNaN(dM))maxH=dM;oTop=oRaw=NaN;fl&=~4;sTop=lTop=cTop;}
      else{oTop=oRaw=NaN;extS(cTop);mode=G;mIdl();}
    }else extS(cTop);
  }else if(nRd&&abs(cTop-lTop)>=EPS){fl|=4;extS(cTop);}
  var ep=endP;if(endP){endP=false;if(jmp&&!jmp.key){jmp=null;dT=clr(dT);}if(!hC()){mode=R;iT=clr(iT);dT=clr(dT);rHld();}}
  if(!bd||!m){if(pinS&&!pinS.done&&mode!==G)pinS.apply();return;}

  var frL=bnd||pres===FR,orig=frL||keepS||pinS||tRdg?oOf(col):0,ins=sz.bar>0?sz.bar+6:sz.inset||0,dm=BoardViewportDOM;
  if(!sz.bar&&frL){var fh=vpElH(anchorToolbarFace());if(fh>0){sz.bar=fh;ins=fh+6;}}
  var lo=dm.measureLayout(bd,orig,sTop,m,fl,!nodes.length,hid,frL),ns=(fl&1)||!nodes.length?anchorCards(true):nodes;
  var pre=!hid&&bnd&&pres===FL&&ns.length?new Map():null;
  if(pre)for(var pn of ns){var pk=anchorId(pn),ph=pk&&!skp(pn)&&!hCache.has(pk)?vpElH(pn):0;if(ph>0)pre.set(pk,ph);}
  Object.assign(sz,{w:vw,h:vh,bounded:bnd,padTop:pTop,inset:ins});
  var nPres=bnd&&vh>0&&ns.length>0&&!vpHas(doc.documentElement,"data-overview")?FR:FL;
  var iD=!!(fl&1)||ns!==nodes||m.count!==ns.length,ks=m.keys;
  if(iD){
    ks=[];nbk=new Map();kbn=new WeakMap();nodes=ns;
    ns.forEach((n,j)=>{var k=anchorId(n)||"i:"+j;ks.push(k);nbk.set(k,n);kbn.set(n,k);});
    m.setItems(ks,k=>{var v=pre?.get(k);return v?(hCache.set(k,v),v):(hCache.get(k)||0);});
  }
  m.setLayout({boardOriginY:lo.bY,topPadding:lo.tPad,bottomPadding:VP_BOT_PAD,moreHeight:lo.mH,moreVisible:!!lo.more,railInset:ins,viewH:vh});
  if(nPres===FR&&pres===FR&&!hid&&(iD||tRdg||keepS?.ap))dm.measureMounted(ns,ks,mSet,mS,mE,iD,pH,g,kOf,skp);
  var rFix=null,fresh=false,isK=!!(keepS?.ap&&keepS.frozen),aTx=!!(isK||tRdg);
  var src=isK?{saved:keepS.frozen.saved,orig:keepS.orig,why:"history",tx:true,ds:0}:tRdg?{saved:tRdg.saved,orig:tRdg.orig,why:GM,tx:true,ds:sTop-tRdg.st}:(rdg?.saved&&mode!==G&&!(fl&4)&&(fl&3))?{saved:rdg.saved,orig:rdg.orig,why:GM,tx:false,ds:0}:null;
  const mkF=(c,nd,off,why,res)=>{var i=c?keyIdx(anchorId(c),m):-1,t1=vpTop(nd),t2=vpTop(c);return i>=0&&t1!=null&&t2!=null?{idx:i,rel:t1-t2,off,why,res,alt:isK?t1-orig-off:0}:null;};
  if(!jmp&&nPres===FR&&!hid){
    if(!isK&&!(fl&4)&&pinS&&!pinS.done&&pinS.ref?.isConnected&&mode!==G)rFix=mkF(anchorOwner(pinS.ref),pinS.ref,pinS.offset,GM);
    else if(src&&pres===FR&&(src.tx||!(fl&4))&&(mode!==G||src.tx)){
      var res=boardReadingResolve(src.saved,col);
      if(res?.card)rFix=mkF(res.card,res.node,res.offset-src.orig-src.ds,src.why,res);
      else if(src.tx&&ns.length){if(mode===G)needF=true;else fresh=true;}
    }
    if(needF&&mode!==G&&ns.length){fresh=true;needF=false;}
  }
  if(!upD)tRdg=null;if(keepS?.ap)keepS.ap=false;

  // 2. COMPUTE & 3. APPLY
  var cp=vpComputeFrame(m,{fl,rdg,sTop,vh,ins,pTop,pH,g,hCache,jmp,endP:ep,rFix,fresh,gest:mode===G,skipD:needF,orig,nPres,pres,mS,mE,ns,mSet});
  if(cp.clrJ){jmp=null;dT=clr(dT);if(mode===J)mode=R;}else if(cp.armJ){mode=J;aDed();}
  app=true;
  try{
    anchorApplySizes(col);
    if(nPres===FR){dm.applyFree(col,bd,ns,ks,cp.mnt,m,lo.bY,lo.tPad,lo.more,mS,mE,pres!==FR||iD);vpSyncObserved(cp.nSet,g);}
    else if(pres===FR||vpHas(col,"data-board-free")){dm.applyFlow(col,bd,ns,lo.more);vpSyncObserved(null,g);}
    if(cp.doW&&(cp.frc||abs(cp.nTop-sTop)>=EPS||cp.beh===SM))wr(cp.nTop,cp.beh,cp.frc,cp.why);
    else if(nPres!==FR&&pinS&&!pinS.done&&mode!==G)pinS.apply();
    pres=nPres;mS=cp.mnt.start;mE=cp.mnt.end;mSet=cp.nSet;vS=cp.vis.start;vE=cp.vis.end;lc=vh>0?RY:M;
    if(!ns.length||vh<=0){endPin();mode=ID;}else if(mode===ID)mode=R;
  }finally{app=false;}

  // 4. PUBLISH
  var nt=cp.nTop;
  if(fresh&&ns[0]){rdg=capR(ns[0],ins+pTop)||{key:ks[0],cardOffset:m.cardY(0)-nt};selK=ks[0];anchorMark(ns[0],true);}
  else if(rFix?.res){var rk0=anchorId(rFix.res.card);if(aTx||!rdg?.saved||rdg.key!==rk0)rdg=capR(rFix.res.node,rFix.off)||{key:rk0,cardOffset:m.cardY(rFix.idx)-nt};}
  else if(rdg?.saved&&!(fl&4)&&!cp.clrJ&&!jmp&&mode!==G){var rki=keyIdx(rdg.key,m);if(rki>=0)rdg.cardOffset=m.cardY(rki)-nt;}
  else if(cp.tVis>=0&&ns[cp.tVis]){var rK=ks[cp.tVis];rdg={key:rK,cardOffset:m.cardY(cp.tVis)-nt,saved:null,orig};if(selK===null||((fl&4)&&!(fl&16)))selK=rK;anchorMark((selK&&nbk.get(selK))||ns[cp.tVis],true);}
  else rdg=null;
  if(nPres===FR){if(typeof boardDialScroll===F)boardDialScroll(m.fractionalIndex(nt,ins));if(typeof virtualReconcile===F)virtualReconcile({nearSet:mSet,leaving:cp.lvg,full:!!(fl&1)});}
}

const goTop=(raw,cl,sm,frc,why)=>{
  if(!bdOf()||pres!==FR){
    if(sm)oTop=oRaw=NaN;wr(cl,sm?SM:I,frc||sm,why,raw);
    if(sm){jmp={key:null,rawTop:raw,tT:cl,smooth:true,token:intent};mode=J;aDed();}else if(why==="jump"){jmp=null;dT=clr(dT);mode=R;}
    return true;
  }
  jmp={key:null,rawTop:raw,smooth:sm,force:frc,why,token:intent};dirty|=16;fOr();return true;
};
function select(t,o={}){
  var isS=typeof t==="string",n=isS?nbk.get(t):t,k=isS?t:kOf(n);
  if(!k)return false;
  selK=k;try{if(typeof ANCHOR_STORE==="string")window.sessionStorage.setItem(ANCHOR_STORE,k);}catch{}
  if(n&&typeof anchorMark===F)anchorMark(n,true);
  if(!o.still){
    intent++;tRdg=null;needF=false;
    var hasB=!!bdOf(),sz=szOf(),bndN=hasB&&(lc===RY?!!sz?.bounded:cBnd()),nt=vpTop(n);
    if((!hasB||(pres!==FR&&!bndN))&&col&&nt!=null){
      var dt=nt-(oOf(col)+(sz?.padTop||0)+(typeof anchorRailInset===F?anchorRailInset():0));
      if(abs(dt)>=EPS)wr(mx(0,(col.scrollTop||0)+dt),o.smooth?SM:I,true,o.why||"jump");
    }else{jmp={key:k,alignTop:!!o.alignTop,smooth:!!o.smooth,jumpOffset:num(o.jumpOffset)?o.jumpOffset:undefined,force:!!o.force,why:o.why||"jump",token:intent};dirty|=17;}
  }else dirty|=1;
  fOr();return true;
}
function jumpRaw(top,o={}){
  if(!col||dead(true))return false;
  intent++;var sm=o.behavior===SM,wSm=!!jmp?.smooth,cur=num(o.knownTop)?o.knownTop:sTop;
  if(o.pin===false)endPin();
  var gr=col.scrollHeight>col.clientHeight?col.scrollHeight-col.clientHeight:NaN;
  var cl=clm(top,num(o.max)?mx(0,o.max):(!isNaN(gr)?mx(gr,isNaN(maxH)?0:maxH):maxOf()));
  if(!o.force&&!wSm&&abs(cl-cur)<=EPS){if(sm){jmp=null;dT=clr(dT);}return false;}
  return goTop(top,cl,sm,!!(o.force||wSm),"jump");
}
const setRaw=(t,r,o={})=>{if(!col||dead(true)||dU)return false;var cl=clm(t,maxOf(o.max));if(!o.force&&abs(cl-sTop)<=EPS)return false;intent++;return goTop(cl,cl,false,!!o.force,r||GM);};
function keep(n,o={},ins,ref,off){
  var h=ins||{scroller:col,apply:noop,end:noop},g=gen;
  if(!col||o.capture===false||dead(true))return h;
  var fr=!!(bdOf()&&pres===FR),rn=ref||n,oo=oOf(col),eo=num(off)?off:num(o.offset)?o.offset:undefined;
  if(!keepS){
    var raw=fr?boardReadingCapture(col,col.scrollTop,rn,eo!=null?oo+eo:undefined):null;
    if(raw?.primary?.inner)lIn=raw.primary.inner;
    keepS={d:0,done:false,ap:false,gen:g,fr,rn,orig:oo,bo:eo??(vpTop(rn)||0)-oo,frozen:raw?boardFreezeReading(raw,oo,col.scrollTop):null};
  }
  var r=keepS,u=false;r.d++;
  const done=()=>{r.done=true;if(keepS===r)keepS=null;};
  h.apply=()=>{
    if(u||r.done||g!==gen)return;u=true;r.ap=true;
    if(r.fr&&r.frozen)rdg={key:r.frozen.key,cardOffset:r.frozen.cardOffset,saved:r.frozen.saved,orig:r.orig};
    if(--r.d>0)return;
    if(r.fr)fOr();else{var nt=vpTop(r.rn),d=nt!=null?nt-oOf(col)-r.bo:0;if(abs(d)>=EPS)wr(clm(sTop+d,maxOf()),I,false,"history");}
    done();
  };
  h.end=()=>{if(!u){u=true;if(!r.done&&--r.d<=0)done();}};
  return h;
}
function pin(ref,off){
  endPin();if(!col||!ref||dead(true))return{done:true,apply:noop,end:noop};
  lIn=ref;var rt=vpTop(ref),g=gen,p={ref,offset:num(off)?off:(rt!=null?rt-oOf(col):0),done:false};
  p.apply=()=>{if(p.done||g!==gen||mode===G)return;if(bdOf()&&pres===FR){invalidate(32,false);return;}var nt=vpTop(ref),pd=nt!=null?nt-oOf(col)-p.offset:0;if(abs(pd)>=EPS)wr(clm(sTop+pd,maxOf()),I,false,GM);};
  p.end=()=>{if(pinS===p)endPin();else p.done=true;};
  pinS=p;mode=P;pT=setTimeout(()=>{if(g===gen)endPin();},1500);
  if(pres!==FR&&typeof ResizeObserver===F){
    pinRO=new ResizeObserver(()=>{if(!p.done&&g===gen)sched();});pinRO.observe(ref);
    var par=ref.parentElement;if(par&&par!==col){pinRO.observe(par);for(var c of col.children||[])if(c!==par)pinRO.observe(c);}
  }
  return p;
}
const cCor=()=>{cAll();endPin();cIn();dU=endP=needF=false;keepS=jmp=tRdg=lIn=null;mode=ID;};
function reset(){
  gen++;intent++;vpDisconnectObservers();unbind();
  var b=bdOf(),dm=dmOf();if((col||b)&&dm)dm.reset(col,b,window.WsCards?.toolbar?.());
  cCor();pH.clear();held.clear();cS=false;selK=rdg=lW=null;
  upD=dirty=sTop=lTop=mS=vS=0;mE=vE=-1;oTop=oRaw=maxH=NaN;
  nodes=[];nbk=new Map();kbn=new WeakMap();mSet=new Set();
  model=createBoardViewportModel();lc="RESET";pres=FL;
  if(typeof virtualReset===F)virtualReset();
  hCache=typeof boardHeightCache===F?boardHeightCache():new Map();
}
function suspend(){
  if(lc===S)return;lc=S;mode=ID;cAll();endPin();jmp=null;
  var b=bdOf(),dm=dmOf();if(col&&b&&dm)dm.applyFlow(col,b,nodes,null);
  if(typeof vpSyncObserved===F)vpSyncObserved(null,gen);pres=FL;
}
var sh={
  bind,dispose:()=>{gen++;unbind();col=null;lc=D;cCor();},owns:e=>!!col&&e===col,
  beginUpdate:r=>{
    if(++upD===1&&!tRdg&&col&&pres===FR&&!dead(true)&&mode!==ID&&bdOf()){var pn=rdg?.saved?.primary?.inner||lIn;tRdg=capR(pn?.isConnected&&col.contains(pn)?pn:null);}
    return{id:++intent,g:gen,reason:r||"update",done:false};
  },
  commitUpdate:t=>{if(t&&!t.done&&t.g===gen){t.done=true;if(upD>0&&--upD===0){dirty|=32;sched();}}},
  keep,pin,hold:(k,fn)=>act()?(held.set(k,fn),true):false,active:act,applying:()=>app
};
var viewport=Object.assign({},sh,{
  reset,flush,invalidate,recordCardSizes,select,endPin,suspendForOverview:suspend,
  restore:()=>{if(!col||dead(true))return;var c=col.scrollTop||0;if(c===0&&sTop>EPS){wr(sTop,I,false,"restore");invalidate(40,true);}else sTop=lTop=c;},
  resumeFromOverview:()=>{if(lc===S){lc=M;mode=R;dirty|=41;flush();}},
  recordViewportSizes:p=>{if(!dead(false)){vpP=Object.assign(vpP||{},p||{});dirty|=8;sched();}},
  releaseNode:(n,o)=>{if(!n)return;dmOf()?.unwrapSlot(n);dmOf()?.clearOffwindow(n);vpUnobserveNode(n);if(!o?.keepCoords){var k=kOf(n);if(k)pH.delete(k);}mSet.delete(n);},
  isNear:(n,s)=>{if(!n)return true;var i=idxOf(n);return num(s)?i<0||abs(i-rIdx())<=s:pres!==FR||mSet.has(n);},
  snapshot:()=>{var m=mdlOf(),i=rdg?keyIdx(rdg.key,m):-1;return col&&rdg&&m?{key:rdg.key,cardOffset:i>=0?m.cardY(i)-col.scrollTop:rdg.cardOffset,scrollTop:col.scrollTop}:null;},
  windowInfo:()=>{var m=mdlOf(),l=nodes,a=pres===FR,si=keyIdx(selK,m),at=(n,fn,fb)=>{var i=idxOf(n);return m&&i>=0?fn(i):fb;};return{active:a,start:a?mS:0,end:a?mE:l.length-1,visStart:vS,visEnd:vE,anchorIdx:si>=vS&&si<=vE?si:rIdx(),list:l,railBefore:0,railList:l,railTotal:l.length,indexOf:idxOf,posOf:n=>at(n,i=>m.cardY(i)),heightOf:n=>at(n,i=>m.heights[i],320)};},
  model:mdlOf,generation:()=>gen,lifecycle:()=>lc,presentation:()=>pres,mode:()=>mode,
  bounded:()=>!!szOf()?.bounded,free:()=>pres===FR,ready:()=>lc===RY,
  pinning:()=>!!(pinS&&!pinS.done),scrolling:()=>!!(raf||iT),selectedKey:()=>selK,reading:()=>rdg,mountedSet:()=>mSet,
  visibleNodes:()=>hidOf()?[]:pres===FR?(vE>=vS&&nodes.length?nodes.slice(vS,vE+1):[]):(typeof anchorCurrent===F&&anchorCurrent()?[anchorCurrent()]:[]),
  notifyResize:c=>{var k=col&&c?kOf(c):null,h=k?vpElH(c):0;if(h>0){pH.set(k,{height:h,gen});dirty|=2;sched();}}
});
var scroll=Object.assign({},sh,{
  jump:jumpRaw,set:setRaw,input:onIn,suspend,transaction:retF,layout:retF,sample:noop,remember:noop,
  drag:(d,st)=>{if(!col||dead(true)||!d?.on||d.scr!==col||!(d.id!=null?pAll.has(d.id):pAll.size)||dU)return false;dU=true;mode=G;aDed();wr(clm(sTop+st,maxOf()),I,false,"jump");sched();return true;},
  keeping:()=>(keepS&&!keepS.done)?keepS:(upD>0?scroll:null),state:()=>mode,bounds:m=>{if(num(m))maxH=m;},
  measure:(t,m)=>{if(lc===S){lc=M;mode=R;}if(num(t))sTop=lTop=t;if(num(m))maxH=m;invalidate(8,false);},
  applyGeometryDelta:(r,o)=>invalidate(o?.layout?33:32,false),syncGeometry:()=>invalidate(32,false),
  release:()=>{if(mode===G)invalidate(4,false);},adoptCancel:()=>cNav(true),
  restoreNode:(el,off)=>{
    if(!el||(off!=null&&!num(off)))return false;
    var k=kOf(el),m=mdlOf(),adj=h=>num(off)?mx(-mx(0,h-120),off):undefined;
    if(!k||!bdOf()){var wi=window.WsBoardAnchor?.windowInfo?.(),py=wi?.posOf?.(el);return num(py)?setRaw(py-(adj(wi.heightOf?.(el)??320)||0),GM):false;}
    return select(el,{keep:true,why:GM,jumpOffset:adj(keyIdx(k,m)>=0?m.heights[keyIdx(k,m)]:320)});
  },
  blocked:()=>mode===G,ready:()=>lc===RY&&mode===R,hasReading:()=>!!rdg
});
Object.defineProperties(scroll,{sampledTop:{get:()=>sTop},last:{get:()=>lW}});
return{viewport,scroll};
})();
function boardGestureActive(){return BoardScroll.active();}
function boardGestureHold(k,f){return BoardScroll.hold(k,f);}
function boardGestureInit(c){return BoardScroll.bind(c);}
function boardGestureDispose(){BoardScroll.dispose();}
window.WsBoardScroll=BoardScroll;window.WsBoardViewport=BoardViewport;
