from base import *
B=OUT/'.backup-v3-pre-tts'
for f,h in load('inputs.json').items():assert sha(B/f)==h==sha(OUT/f)
doc=(B/'document.html').read_text()
def mini(v):return json.dumps(v,ensure_ascii=False,separators=(',',':'))
old=mini(man);fallback=mini(src[72]['voiceSync']);settle=mini(man['slots'][5]['settleMs'])
z=load(S/'sync-manifest.json')
s=z['steps'][72]
assert s['visualSettleMs']==5528 and s['motionRate']==1.0
assert s['voiceSync']['words'][-1]['atMs']==3348
for row in [man['steps'][72],src[72]]:
 row.update(voiceSync=s['voiceSync'],motionRate=1.0)
src[72]['settleMs']=man['motion']['settleMs'][72]=man['slots'][5]['settleMs'][6]=5528
ko={
0:'모델은 지금까지의 내용을 바탕으로',
1:'토큰 하나를 예측합니다.',
4:'또 한 번.',
6:'유용한 답변도,',
8:'모두 다음 토큰을 예측하는 데 쓰입니다.',
9:'입력이 길어지면 두 가지 대가를 치릅니다.',
10:'먼저 정확도죠. 맥락이 너무 많으면 뻔한 선택도 헷갈립니다.',
11:'다음은 비용입니다. 입력이 열 배면 요금도 열 배죠.',
12:'똑같이 간단한 도구를 한 번 불러도요.',
13:'그래서 정리합니다.',
14:'핵심은 요약하고 나머지는 버립니다.',
21:'압축할 때마다 다시 불러옵니다.',
22:'격주로 새 최상위 모델이 나오는 듯합니다.',
24:'파일 목록을 뽑고 ‘OK’를 출력하는 간단한 도구 호출도 잘하고,',
25:'밀레니엄 난제도 그만큼 잘 풉니다. 두 작업의 요금은 똑같죠.',
28:'브랜드는 잠시 잊죠. 네 등급이면 됩니다.',
29:'파일 이름 변경은 가장 싼 모델로 충분하죠.',
30:'널 검사가 빠졌다면 한 단계 위면 됩니다.',
31:'경쟁 상태의 원인을 찾으려면 좀 더 고민해야죠.',
32:'큐가 락 프리임을 증명할 땐요? 저라면 최고급 모델을 쓰죠.',
33:'일마다 알맞은 모델을 고르면 똑같은 일을 훨씬 적은 비용으로 해낼 수 있습니다.',
35:'일이 한두 개라면 직접 압축하고 메모하고 모델을 고르기도 쉽죠.',
36:'일이 쌓이면 지침과 맥락을 빠짐없이 챙기는 것만도 금세 버거워집니다.',
37:'수십 가지 일을 동시에 진행하면 더는 이 모든 걸 손으로 챙길 수 없죠.',
40:'역할은 셋만 알면 됩니다.',
42:'담당 리드,',
43:'그리고 뒤에서 일하는 워커들입니다.',
44:'무엇을 만들고 싶은지 리드에게 쉬운 말로 설명하세요.',
45:'동료에게 말하듯이요.',
46:'컨텍스트 압축, 메모, 일 나누기, 독립 검증까지 리드가 뒤에서 모두 처리합니다.',
47:'원하는 바를 분명히 전달하면 됩니다.',
49:'가장 중요한 건 생각을 정확히 전하는 겁니다. 리드가 올리는 카드 세 종류에 마지막 확인 카드가 하나 더 있죠.',
50:'‘사과는 과일로 분류하겠습니다.’ 이런 명백한 사실은 기록만 합니다.',
51:'금요일까지 나무 백 그루를 베야 한다면요? 리드는 도끼 대신 전기톱을 고르고 이유를 기록합니다.',
52:'파르페에 딸기를 올릴까요, 바나나를 올릴까요? 리드는 딸기를 추천하고 이유를 설명한 뒤 기다립니다.',
53:'취향과 우선순위는 당신 몫이죠. 오늘은 바나나로 하죠.',
54:'일이 끝나면 마지막 확인 카드가 옵니다. ‘바나나를 얹은 파르페를 받으셨나요?’',
55:'요청한 대로 됐는지 직접 확인하고 나서야 일이 끝납니다.',
56:'좋아요, 질문에 다 답했습니다. 그사이 리드는 계속 일했고…',
57:'…잠깐, 그 답이 어디 있었죠? 로그 800줄을 위아래로 뒤지다 보면 금세 지칩니다.',
58:'그래서 실시간 화이트보드가 있습니다. 계속 갱신되는 요약 옆에 남은 질문과 합의한 내용이 주제별로 모이죠.',
59:'스크롤 없이 한눈에 보고 답하면 리드는 계속 일합니다.',
60:'네 등급 기억하시죠? 플레이북은 모델을 고정하지 않고 small, medium, large, xlarge 중 하나를 요청합니다.',
61:'실시간 라우팅 그래프가 각 등급을 Claude, Codex, Gemini에 연결합니다.',
62:'더 명료하게 글을 쓰거나 미묘한 버그를 잘 찾는 모델은 몇 주마다 바뀝니다. 한도가 빠듯해지기도 하죠.',
63:'경로를 한 번만 바꾸면 모든 플레이북에 반영됩니다.',
64:'콕핏 한 곳에서 서비스별 사용량, 캐시 적중 현황, 한도 초기화 시점을 확인합니다.',
65:'저희도 Werkschaft로 Werkschaft를 만듭니다. 35일간 827억 토큰을 썼고 캐시 적중률은 95.3%였죠.',
66:'이 밖에도 많습니다.',
67:'티켓 맵, 커밋 그래프,',
68:'실시간 파일 미리보기, 락 타임라인,',
71:'Werkschaft는 에이전트가 가장 잘 압니다. 그냥 물어보세요.',
72:'‘문서 리뷰를 좀 더 가볍게 하고, 또 뭘 조정할 수 있는지도 보여 줘.’',
73:'압축, 라우팅, 메모, 후속 조치까지 반복 작업은 콕핏이 맡습니다.',
74:'본업에 집중하면 됩니다.',
}
for j,t in ko.items():
 for rows in [src,man['steps'],man['scenes'][0]['beats'],man['scenes'][0]['segments'],z['steps']]:
  assert rows[j]['step']==j and rows[j]['en']==src[j]['en']
  rows[j]['ko']=t
for group in script['stats']['perChapter']:
 group['maxKoChars']=max(len(r['ko']) for r in src if r['chapter']==group['chapter'])
script['stats']['maxKoChars']=max(len(r['ko']) for r in src)
print('KO revised',len(ko),'max',script['stats']['maxKoChars'])
stage=D/'lock'
stage.mkdir(exist_ok=True)
save(stage/'voiceover-script.json',script)
man['voiceoverScript']['sha256']=sha(stage/'voiceover-script.json')
save(stage/'narration-manifest.json',man)
for prev,new in [(old,mini(man)),('return '+fallback+';','return '+mini(s['voiceSync'])+';'),("'s06-just-ask-finale',"+settle,"'s06-just-ask-finale',"+mini(man['slots'][5]['settleMs']))]:
 assert doc.count(prev)==1
 doc=doc.replace(prev,new)
assert json.loads(re.search(r'id="mg-narration-manifest">(.*?)</script>',doc)[1])==man
(stage/'document.html').write_text(doc)
for f in ('voiceover-script.json','narration-manifest.json','document.html','preview/index.html'):
 p=OUT/f
 assert not p.is_symlink() and sha(p)==load('inputs.json')[f]
 tmp=p.parent/('.'+p.name+'.stage2.tmp')
 with tmp.open('xb') as o:o.write((stage/('document.html' if f.startswith('preview/') else f)).read_bytes())
 tmp.chmod(p.stat().st_mode&0o777)
 tmp.replace(p)
print('document locked')
z['documentSha256']=sha(OUT/'document.html')
assert z['documentSha256']==sha(OUT/'preview/index.html')
save(S/'sync-manifest.json',z)
save('locked-inputs.json',{f:sha(OUT/f) for f in load('inputs.json')})
print(load('locked-inputs.json'))
