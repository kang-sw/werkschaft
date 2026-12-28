# Act 2 text-node map, per section id. Keys are exact text between '>' and '<'. Unlisted nodes stay (code, brands, paths).
S04 = {
    'Agents': '에이전트', 'running ': '실행 ', 'done ': '완료 ', 'explore': '탐색', 'implement': '구현', 'test': '테스트',
    'read-only review': '읽기 전용 리뷰', 'review': '리뷰',
    'map every refresh call site': '갱신 호출부 전부 파악', 'single-flight token refresh': '토큰 갱신 중복 방지', 'fresh eyes on the diff': '새 눈으로 변경점 검토',
    'Compaction': '컨텍스트 압축', 'Notes': '노트', '6 saved': '6건 저장', 'Dispatch': '작업 분배', '4 agents': '에이전트 4개',
    'manual clicks': '번의 수동 클릭',  # after <b>0</b>
    'WHAT YOU SEE': '눈에 보이는 건', 'UNDER THE SURFACE': '물밑에서는',
    'reads the code': '코드 읽기', 'writes the change': '코드 수정', 'proves it runs': '실행으로 검증', 'checks it fresh': '새 눈으로 검토',
    'YOU': '여러분', 'LEAD': '리드', 'WORKERS': '워커',
    'Decide what gets built': '무엇을 만들지 결정', 'Single point of contact': '대화 창구는 하나',
    'Refactor token refresh and check for race conditions.': '토큰 갱신을 리팩터링하고 경쟁 상태도 확인해 줘.',
    'Lead': '리드', 'On it.': '바로 시작할게요.', 'Message auth-lead…': 'auth-lead에게 메시지…',
    'LOCAL MULTI-AGENT COCKPIT': '로컬 멀티 에이전트 콕핏',
    'Only': '알아', 'three': '둘', 'roles': '역할은', 'to': '딱', 'know.': '셋.',
}
S05A = {
    'Refactor token refresh and check for race conditions.': S04['Refactor token refresh and check for race conditions.'],
    'Lead': '리드', 'On it.': S04['On it.'],
    'WHERE WAS THAT ANSWER? · 840 LINES': '아까 그 답이 어디 있더라? · 840줄', 'L 1 / 840': '1 / 840줄',
    'POLICY': '정책', 'TECHNICAL': '기술', 'ANNOUNCED': '공지', 'CHECK': '확인', ' CHECK': ' 확인',
    'Topping for your parfait?': '파르페에 뭘 올릴까요?',
    'a. Strawberries (recommended)&nbsp;&nbsp;·&nbsp;&nbsp;b. Bananas': 'a. 딸기 (추천)&nbsp;&nbsp;·&nbsp;&nbsp;b. 바나나',
    'b. Bananas': 'b. 바나나', 'Bananas it is. Back to token refresh.': '바나나로 하겠습니다. 토큰 갱신 작업으로 돌아갈게요.',
    'Tests are green. Checking the store under load next.': '테스트는 모두 통과했습니다. 이제 부하를 걸어 저장소를 확인합니다.',
    'Found it: two refreshes can write at once. Sending both through one lock.': '찾았습니다. 갱신 두 건이 동시에 쓰고 있네요. 둘 다 같은 락을 거치게 하겠습니다.',
    'Refresh is clean. Moving on to the API middleware.': '갱신은 깔끔합니다. 다음은 API 미들웨어입니다.',
    'One more full pass before I hand it to review.': '리뷰에 넘기기 전에 전체를 한 번 더 돌립니다.',
    'Whiteboard': '화이트보드', 'live': '실시간', ' open': '건 대기', 'ALL SETTLED · ZERO SCROLL': '모두 결정 · 스크롤 0회',
    'TOPICS': '주제', 'parfait': '파르페', 'token-refresh': '토큰 갱신', 'docs-tour': '문서 투어', 'release-notes': '릴리스 노트',
    'settled': '결정됨', 'research': '조사', 'wait': '대기', 'agreed': '합의됨', 'open': '대기',
    'Bananas on top': '바나나 올린 파르페', 'OK': '확인', 'One refresh at a time per session': '세션마다 갱신은 한 번에 하나만', 'Logged': '기록됨',
    'Two tabs refresh without a logout': '탭 두 개로 갱신해도 로그아웃 없음', 'Tried with two tabs and a slow network.': '탭 두 개와 느린 네트워크로 확인했습니다.',
    'Race suite is clean': '경쟁 상태 테스트 통과', 'go test -race, three runs, zero races.': 'go test -race 3회 실행, 경쟁 상태 0건.',
    'Recap': '요약', 'agreed so far': '지금까지 합의한 내용', 'Bananas on the parfait': '파르페엔 바나나', 'One refresh at a time': '갱신은 한 번에 하나만',
    'Race suite gates the merge': '경쟁 상태 테스트 통과 후 머지', 'Old sessions stay signed in': '기존 세션은 로그인 유지',
    'Waiting for you': '답변 대기 중', '2 checks to confirm': '확인할 카드 2건', 'Working': '작업 중', 'Merging token refresh': '토큰 갱신 머지 중',
    'Reply to Lead…': '리드에게 답장…', 'All OK': '모두 확인', 'Send': '전송',
    'Settled facts': '정해진 사실', 'recorded, not asked': '묻지 않고 기록', 'fruit': '과일', 'Classify apples': '사과는 과일로', 'as fruit.': '분류합니다.',
    'Already settled. No need to ask you.': '이미 정해진 사실이라 묻지 않습니다.', 'Recorded · auto-proceeds': '기록 완료 · 자동 진행', 'Apples are fruit': '사과는 과일',
    'Engineering calls': '기술적 판단', 'decided, with a reason': '이유까지 남기고 결정', '100 trees to fell by Friday ': '금요일까지 나무 100그루 ',
    'Chainsaw over axe': '도끼 대신 전기톱', 'Why': '이유', 'Deadline favors power tool over hand axe': '기한을 맞추려면 도끼보다 전동 공구',
    'Your calls': '여러분의 선택', 'asked, then it waits': '묻고 기다립니다', ' Strawberries': ' 딸기', 'Recommended': '추천',
    'Recommended: yogurt parfaits usually go with strawberries.': '요거트 파르페에는 보통 딸기가 잘 어울립니다.', ' Bananas': ' 바나나',
    'WAITING FOR YOU': '답변을 기다리는 중', 'Answered: b. Bananas': '답변: b. 바나나',
    'The result': '결과 확인', 'confirmed by you': '직접 보고 마무리', 'Did you get your parfait': '바나나 올린 파르페,', 'with bananas on top?': '잘 받으셨나요?',
    'Delivered with bananas per your choice (b).': '고르신 대로(b) 바나나를 올렸습니다.', 'Verified · Ready to close': '확인 완료 · 마무리 가능', 'Verified': '확인 완료',
    'Make the parfait': '파르페 만들기', 'done': '완료',
    'What’s in your head, across cleanly.': '머릿속 의도를 오해 없이 그대로.', 'Three kinds of card. Plus a final check.': '카드는 세 종류. 그리고 마지막 확인.',
    # QUESTIONS letter spans: replace the nine <span>X</span> by <span>질</span><span>문</span> (driver uses qa, count is free)
    # flood code comments and '… N more lines': take from ko.tsv (외 N줄)
}
USAGE = {  # shared by s05b and the s06 wall tile
    'Plan usage': '플랜 사용량', 'Synced': '동기화 완료', 'Progress': '진행률', 'Timeline': '타임라인', 'Token matrix': '토큰 매트릭스', '35-day heatmap': '35일 히트맵',
    'active': '활성', '5H': '5시간', '7D': '7일',  # .s5b .ln em width 24 -> about 38px
    'Tokens logged': '누적 토큰 · 827억 개', 'Werkschaft, built with Werkschaft': 'Werkschaft로 만드는 Werkschaft',
    'Cache hit rate': '캐시 적중률', 'across all providers': '모든 서비스 합산', 'Last ': '최근 ', ' days': '일', 'less ': '적음 ', ' more': ' 많음',
    '−35d': '35일 전', '−28d': '28일 전', '−21d': '21일 전', '−14d': '14일 전', '−7d': '7일 전', 'today': '오늘',
}
S05B = dict(USAGE, **{
    'Tier routing': '등급 라우팅', 'live': '실시간', 'Playbooks': '플레이북', 'Tiers': '등급', 'Harnesses': '하네스',
    'EXPLORE': '탐색', 'PROSE': '글쓰기', 'REVIEW': '리뷰', 'WORKER': '워커', 'Inherited by all playbooks': '모든 플레이북에 반영 완료',
    'clearest prose': '가장 명료한 글', 'sharpest review': '가장 날카로운 리뷰',  # .best chips: right edge must stay <= 1200
    'Tokens, 35 days': '35일간 토큰', 'Cache hit': '캐시 적중', 'Quota resets in': '한도 초기화까지',
    '7D Sun 07:00': '7일 한도 일요일 07:00', '7D Mon 09:00': '7일 한도 월요일 09:00', '7D Sun 08:17': '7일 한도 일요일 08:17',
})
DICT = '문서 리뷰는 좀 가볍게 해주고, 또 뭘 바꿀 수 있는지도 알려줘.'
S06 = dict(USAGE, **{
    'Ticket map': '티켓 맵', 'Map': '맵', 'Matrix': '매트릭스', 'ready': '준비', 'epic': '에픽', 'done': '완료', 'todo': '할 일', 'idea': '아이디어',
    'Auth': '인증', 'hardening': '강화', 'Token refresh': '토큰 갱신', 'lock': '락', 'Refresh race': '갱신 경쟁', 'suite': '테스트',
    'Session': '세션', 'audit log': '감사 로그', 'Retry': '재시도', 'budget': '한도', 'Refresh': '갱신', 'metrics': '지표', 'Passkey': '패스키', 'sign-in': '로그인',
    'Git graph': 'Git 그래프', 'Merge token refresh lock': '토큰 갱신 락 머지', 'Cover the race under load': '부하 중 경쟁 상태 테스트',
    'Serialize refresh per session': '세션별 갱신 직렬화', 'Heatmap for 35 days': '35일 히트맵 추가', 'Draw the banana slices': '바나나 조각 그리기',
    'Whiteboard recap panel': '화이트보드 요약 패널', 'Storyboard the parfait': '파르페 스토리보드', 'Queue the heavy builds': '무거운 빌드는 대기열로',
    'Route medium to Claude': 'medium을 Claude로 배정', 'Usage cards per provider': '서비스별 사용량 카드',
    '2m': '2분', '9m': '9분', '21m': '21분', '34m': '34분', '40m': '40분', '1h': '1시간', '2h': '2시간', '3h': '3시간', '5h': '5시간',
    'Files': '파일', 'live preview': '실시간 미리보기', 'reloaded': '새로고침됨',
    'Execution locks': '실행 락', '3 running': '3건 실행 중', '1 queued': '1건 대기', '−15m': '15분 전', '−10m': '10분 전', '−5m': '5분 전', 'now': '지금',
    'Local 1': '로컬 1', 'Local 2': '로컬 2', 'Remote 1': '원격 1', 'Queue': '대기열', 'race suite': '경쟁 테스트', 'unit tests': '단위 테스트',
    'web build': '웹 빌드', 'full test run': '전체 테스트', 'desktop package': '데스크톱 패키지',
    'Tracker': '트래커', 'Board': '보드', 'Wiki': '위키', 'Open': '대기', 'Doing': '진행 중', 'Done': '완료',
    'Passkey sign-in': '패스키 로그인', 'Retry budget': '재시도 한도', 'Refresh metrics': '갱신 지표', 'Docs tour': '문서 투어', 'Refresh lock': '갱신 락',
    'Parfait policy': '파르페 정책', 'Refresh design': '갱신 설계', 'Voice notes': '음성 메모',
    'Toppings are the owner’s call. The lead recommends, explains why, then waits.': '토핑은 오너가 정합니다. 리드는 추천하고 이유를 설명한 뒤 기다립니다.',
    '3 linked tickets': '연결된 티켓 3건', 'edited 2m ago': '2분 전 수정', 'Today’s call': '오늘의 결정', 'b. Bananas': 'b. 바나나',
    'Terminal': '터미널', 'tests': '테스트', 'logs': '로그', '8f2c1ab Merge token refresh lock': '8f2c1ab 토큰 갱신 락 머지', '  no races found': '  경쟁 상태 없음',
    'Companion': '컴패니언', 'All green. Want the release notes next?': '모두 통과! 릴리스 노트도 쓸까요?',
    'See and change how Werkschaft works for you': 'Werkschaft 동작을 보고 바꾸기', 'Turn a request into a ticket': '요청을 티켓으로 만들기', 'Ask for an independent review': '독립 리뷰 요청하기',
    ' Make review lighter for docs, and show me what else I can tune.': ' ' + DICT,
    'Got it — I’ll lighten review for docs-only changes and walk you through three features you haven’t tried yet.':
        '네, 문서만 바뀔 때는 리뷰를 가볍게 하겠습니다. 아직 안 써 보신 기능 세 가지도 함께 소개할게요.',
    'docs review: lighter': '문서 리뷰: 가볍게', '3 features to try': '써 볼 기능 3가지', 'Message auth-lead…': S04['Message auth-lead…'],
    'Listening…': '듣는 중…', 'Refining…': '다듬는 중…',
    'Compaction': '컨텍스트 압축', 'Tier Routing': '등급 라우팅', 'Notes': '노트', '6 saved': '6건 저장', 'Whiteboard': '화이트보드', 'all settled': '모두 결정',
    'Local-First': '로컬 우선', 'Multi-Agent Engineering Cockpit': '멀티 에이전트 엔지니어링 콕핏',
    # l1 "The plumbing runs itself." -> 잔일은 / 알아서 / 돌아가고,   l2 "You stay on the work." -> 여러분은 / 일에만 / 집중하세요.  (rewrite spans, counts are free)
})
# JS string edits, Act 2: s05a  lno.text('L '+ln+' / 840') -> ln+' / 840줄'
#   s06  t4e.text(fl>0.5?'ready':'todo') -> '준비':'할 일' ; 'waiting '+mmss -> '대기 ' ; wd6 spans + VS fallback words <- steps_ko.VOICE ; settle array 5528 -> 6540 ; data-hold-ms of step 72 -> 7000
#   s04  var REQ="Refactor…" -> Korean REQ (typing uses REQ.length)
