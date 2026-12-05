/* Portable simulated API: UI owns editable state; adapter owns fixture and handoff contracts. */
window.MockAPI = (() => {
 const times=[0,.45,.85,1.5,2.2,2.74];
 const fixture = name => ({name,duration:2.74,loop:[.85,2.2],keys:times.map((t,i)=>({t,locked:i===0||i===2,easing:'Ease-In-Out',pose:{}}))});
 return {
  async loadClip({name}) {return {data:fixture(name),error:null};},
  async coauthor({message,context}) {
   await new Promise(r=>setTimeout(r,550));
   if(!message.trim()) return {data:null,error:{code:'EMPTY_MESSAGE',message:'요청 내용을 입력하세요.'}};
   const t=context.time??0.85;
   return {data:{reply:context.review
    ? '4분할 점검 완료: 정면에서 손–폰 정렬, 측면에서 가슴과 폰의 깊이 간격, 상단에서 손목 방향을 확인했습니다. 실제 메시 충돌 검사는 프로덕션 리그에서 수행합니다.'
    : '잠금 '+t.toFixed(2)+'s 포즈와 '+(context.snapshot?'4분할 깊이 점검 이미지를':'선택 본을')+' 확인했어요. 앵커는 유지하고 ['+t.toFixed(2)+'s → 2.20s] 사이에 1.20s 준비, 1.65s 시선 이동, 2.20s 안착 키를 제안합니다. 현재 키는 변경하지 않았습니다.',proposal:[1.2,1.65,2.2]},error:null};
  }
 };
})();
