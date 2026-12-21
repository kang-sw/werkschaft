/* Werkschaft Mail Extension — Decoupled Mock API Adapter v2 (ws-ext/v1 mail contract shape)
 * Unified Multi-Draft model: all human & AI unsent drafts live in 임시보관함 and bind to the Draft Tab Strip.
 * All state lives strictly in JS memory (zero browser storage, zero late network calls).
 */
(function (global) {
  'use strict';

  const SELF_USER = {
    id: 'u-self',
    name: '강승우',
    title: '수석연구원',
    dept: '생산기술본부 · 자동화설비팀',
    email: 'kang.sw@hanbit-tech.co.kr',
    initials: '강승'
  };

  function makeSvgDataUri(svgMarkup) {
    return 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(svgMarkup.trim());
  }

  const INLINE_IMAGES = {
    kpiChart: makeSvgDataUri(`
      <svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 560 190" width="560" height="190">
        <rect width="560" height="190" rx="10" fill="#16181c"/>
        <text x="20" y="28" fill="#e7e7e4" font-family="system-ui,sans-serif" font-size="13" font-weight="700">3공장 라인별 Q3-Q4 설비 종합효율(OEE) 및 예방정비 추이</text>
        <text x="20" y="45" fill="#a2a6ad" font-family="system-ui,sans-serif" font-size="10.5">목표치 92.0% 대비 A·C라인 안정권, B라인 서보모터 점검 후 회복 예상</text>
        <line x1="48" y1="70" x2="536" y2="70" stroke="#7aa2ff" stroke-dasharray="4 4" stroke-opacity="0.55"/>
        <text x="538" y="73" fill="#7aa2ff" font-family="monospace" font-size="9.5" text-anchor="end">목표 92%</text>
        <line x1="48" y1="150" x2="536" y2="150" stroke="#363a42"/>
        <g font-family="monospace" font-size="10" fill="#a2a6ad" text-anchor="middle">
          <rect x="74" y="64" width="38" height="86" rx="4" fill="#6cc39a"/>
          <text x="93" y="58" fill="#e7e7e4">94.2%</text>
          <text x="93" y="168">A라인</text>
          <rect x="166" y="88" width="38" height="62" rx="4" fill="#e0a36c"/>
          <text x="185" y="82" fill="#e0a36c">86.4%</text>
          <text x="185" y="168">B라인</text>
          <rect x="258" y="69" width="38" height="81" rx="4" fill="#6cc39a"/>
          <text x="277" y="63" fill="#e7e7e4">92.8%</text>
          <text x="277" y="168">C라인</text>
          <rect x="350" y="76" width="38" height="74" rx="4" fill="#7aa2ff"/>
          <text x="369" y="70" fill="#d3defb">90.5%</text>
          <text x="369" y="168">D라인</text>
          <rect x="442" y="60" width="38" height="90" rx="4" fill="#6cc39a"/>
          <text x="461" y="54" fill="#e7e7e4">95.1%</text>
          <text x="461" y="168">포장동</text>
        </g>
      </svg>
    `),
    layoutDiagram: makeSvgDataUri(`
      <svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 560 165" width="560" height="165">
        <rect width="560" height="165" rx="10" fill="#16181c"/>
        <text x="20" y="26" fill="#e7e7e4" font-family="system-ui,sans-serif" font-size="12.5" font-weight="700">3공장 B라인 서보·PLC 교체 구간 및 안전 차단 블록도</text>
        <rect x="24" y="48" width="118" height="66" rx="8" fill="#1e2024" stroke="#6cc39a" stroke-opacity="0.5"/>
        <text x="83" y="74" fill="#e7e7e4" font-family="system-ui,sans-serif" font-size="11.5" font-weight="700" text-anchor="middle">1구간 · 투입부</text>
        <text x="83" y="94" fill="#6cc39a" font-family="system-ui,sans-serif" font-size="10" text-anchor="middle">정상 가동 유지</text>
        <path d="M142 81 L170 81" stroke="#a2a6ad" stroke-width="2"/>
        <rect x="172" y="42" width="176" height="78" rx="8" fill="#243457" stroke="#7aa2ff" stroke-opacity="0.7"/>
        <text x="260" y="68" fill="#d3defb" font-family="system-ui,sans-serif" font-size="12" font-weight="700" text-anchor="middle">2구간 · B-04 서보/PLC</text>
        <text x="260" y="88" fill="#e0a36c" font-family="system-ui,sans-serif" font-size="10.5" text-anchor="middle">전원 격리 · 12/26 09:00~17:00</text>
        <text x="260" y="106" fill="#a2a6ad" font-family="monospace" font-size="9.5" text-anchor="middle">LOTO #B04-2612</text>
        <path d="M348 81 L376 81" stroke="#a2a6ad" stroke-width="2"/>
        <rect x="378" y="48" width="156" height="66" rx="8" fill="#1e2024" stroke="#e0a36c" stroke-opacity="0.55"/>
        <text x="456" y="74" fill="#e7e7e4" font-family="system-ui,sans-serif" font-size="11.5" font-weight="700" text-anchor="middle">3구간 · 비전검사/배출</text>
        <text x="456" y="94" fill="#e0a36c" font-family="system-ui,sans-serif" font-size="10" text-anchor="middle">우회 버퍼 연계 (40% 부하)</text>
        <text x="24" y="144" fill="#a2a6ad" font-family="system-ui,sans-serif" font-size="10">* 우회 컨베이어 시운전은 12/25 야간교대 직후 30분 사전 검증 예정</text>
      </svg>
    `),
    thermalMap: makeSvgDataUri(`
      <svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 560 160" width="560" height="160">
        <rect width="560" height="160" rx="10" fill="#16181c"/>
        <text x="20" y="26" fill="#e7e7e4" font-family="system-ui,sans-serif" font-size="12.5" font-weight="700">열화상 진단 요약 — 주배전반 #3 / 인버터 캐비닛 온도 분포</text>
        <rect x="24" y="44" width="245" height="92" rx="8" fill="#1e2024"/>
        <circle cx="96" cy="90" r="32" fill="#e0a36c" fill-opacity="0.28"/>
        <circle cx="96" cy="90" r="16" fill="#f0797e" fill-opacity="0.62"/>
        <text x="150" y="78" fill="#f0797e" font-family="monospace" font-size="14" font-weight="700">68.4°C</text>
        <text x="150" y="96" fill="#e7e7e4" font-family="system-ui,sans-serif" font-size="11">인버터 단자 #2</text>
        <text x="150" y="114" fill="#a2a6ad" font-family="system-ui,sans-serif" font-size="10">권고 상한 60°C 초과</text>
        <rect x="288" y="44" width="248" height="92" rx="8" fill="#1e2024"/>
        <circle cx="360" cy="90" r="28" fill="#6cc39a" fill-opacity="0.22"/>
        <circle cx="360" cy="90" r="14" fill="#6cc39a" fill-opacity="0.52"/>
        <text x="414" y="78" fill="#6cc39a" font-family="monospace" font-size="14" font-weight="700">41.2°C</text>
        <text x="414" y="96" fill="#e7e7e4" font-family="system-ui,sans-serif" font-size="11">주배전반 모선</text>
        <text x="414" y="114" fill="#a2a6ad" font-family="system-ui,sans-serif" font-size="10">정상 범위 유지</text>
      </svg>
    `),
    budgetChart: makeSvgDataUri(`
      <svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 560 155" width="560" height="155">
        <rect width="560" height="155" rx="10" fill="#16181c"/>
        <text x="20" y="26" fill="#e7e7e4" font-family="system-ui,sans-serif" font-size="12.5" font-weight="700">2026 Q4 설비 보전 예산 집행 현황 (단위: 백만원)</text>
        <g font-family="system-ui,sans-serif" font-size="11">
          <text x="24" y="60" fill="#a2a6ad">예방정비 부품</text>
          <rect x="132" y="48" width="320" height="16" rx="4" fill="#2b2d32"/>
          <rect x="132" y="48" width="246" height="16" rx="4" fill="#7aa2ff"/>
          <text x="464" y="60" fill="#e7e7e4" font-family="monospace">76.8% (115 / 150)</text>
          <text x="24" y="94" fill="#a2a6ad">외주 엔지니어링</text>
          <rect x="132" y="82" width="320" height="16" rx="4" fill="#2b2d32"/>
          <rect x="132" y="82" width="198" height="16" rx="4" fill="#6cc39a"/>
          <text x="464" y="94" fill="#e7e7e4" font-family="monospace">61.9% (52 / 84)</text>
          <text x="24" y="128" fill="#a2a6ad">긴급 예비품</text>
          <rect x="132" y="116" width="320" height="16" rx="4" fill="#2b2d32"/>
          <rect x="132" y="116" width="284" height="16" rx="4" fill="#e0a36c"/>
          <text x="464" y="128" fill="#e0a36c" font-family="monospace">88.7% (44.4 / 50)</text>
        </g>
      </svg>
    `)
  };

  const ADAPTER_INFO = {
    plugin_id: 'hanbit-groupware-mail',
    plugin_name: '한빛 그룹웨어 메일',
    workspace_id: 'ws-hanbit-hq',
    workspace_name: '한빛테크놀로지 본사',
    account_email: SELF_USER.email,
    account_name: SELF_USER.name,
    status: 'connected',
    synced_at: '방금 전',
    capabilities: [
      'mail',
      'send',
      'user_directory',
      'search',
      'write_to_self',
      'read_receipt',
      'quick_attach',
      'folder_create',
      'ai_coauthor'
    ]
  };

  const DIRECTORY = [
    { id: 'c1', name: '김도현', title: '팀장', dept: '생산기술본부 · 자동화설비팀', email: 'dh.kim@hanbit-tech.co.kr', ext: '3102', initials: '김도' },
    { id: 'c2', name: '박서연', title: '책임연구원', dept: '생산기술본부 · 자동화설비팀', email: 'sy.park@hanbit-tech.co.kr', ext: '3115', initials: '박서' },
    { id: 'c3', name: '이정훈', title: '선임엔지니어', dept: '3공장 설비보전파트', email: 'jh.lee@hanbit-tech.co.kr', ext: '4420', initials: '이정' },
    { id: 'c4', name: '최유진', title: '차장', dept: '품질경영실 · 신뢰성검증팀', email: 'yj.choi@hanbit-tech.co.kr', ext: '2208', initials: '최유' },
    { id: 'c5', name: '정민수', title: '과장', dept: '구매·재무팀 · 설비구매파트', email: 'ms.jung@hanbit-tech.co.kr', ext: '1540', initials: '정민' },
    { id: 'c6', name: '한지민', title: '파트장', dept: 'IT인프라팀 · 보안운영파트', email: 'jm.han@hanbit-tech.co.kr', ext: '1109', initials: '한지' },
    { id: 'c7', name: '오태성', title: '상무', dept: '생산기술본부', email: 'ts.oh@hanbit-tech.co.kr', ext: '3001', initials: '오태' },
    { id: 'c8', name: '윤하늘', title: '대리', dept: '환경안전팀 · EHS파트', email: 'hn.yoon@hanbit-tech.co.kr', ext: '2810', initials: '윤하' },
    { id: 'c9', name: '송재원', title: '수석매니저', dept: '미쓰비시FA 기술지원 (외부)', email: 'jw.song@mfa-partner.co.kr', ext: '-', initials: '송재' },
    { id: 'c10', name: '임채원', title: '매니저', dept: '경영지원팀 · 사내커뮤니케이션', email: 'cw.lim@hanbit-tech.co.kr', ext: '1044', initials: '임채' }
  ];

  const initialFolders = [
    { id: 'f-all', name: '전체메일', group: 'virtual', role: 'all', icon: 'layers', ai_read_allowed: true, ai_configurable: false },
    { id: 'f-inbox', name: '받은메일함', group: 'core', role: 'inbox', icon: 'inbox', ai_read_allowed: true, ai_configurable: true },
    { id: 'f-starred', name: '중요메일', group: 'virtual', role: 'starred', icon: 'star', ai_read_allowed: true, ai_configurable: false },
    { id: 'f-attach', name: '첨부메일', group: 'virtual', role: 'attachments', icon: 'paperclip', ai_read_allowed: true, ai_configurable: false },
    { id: 'f-sent', name: '보낸메일함', group: 'core', role: 'sent', icon: 'send', ai_read_allowed: true, ai_configurable: true, adapter_badge: '수신확인' },
    { id: 'f-drafts', name: '임시보관함', group: 'core', role: 'drafts', icon: 'file-edit', ai_read_allowed: false, ai_configurable: true },
    { id: 'f-self', name: '내게쓴메일함', group: 'adapter', role: 'self', icon: 'bookmark', ai_read_allowed: true, ai_configurable: true, adapter_badge: '빠른첨부' },
    { id: 'f-approval', name: '보낸승인메일함', group: 'adapter', role: 'approval_sent', icon: 'shield-check', ai_read_allowed: false, ai_configurable: true },
    { id: 'f-proj', name: '★ 프로젝트/설비검토', group: 'custom', role: 'custom', icon: 'folder', ai_read_allowed: true, ai_configurable: true },
    { id: 'f-support', name: '기술지원', group: 'custom', role: 'custom', icon: 'folder', ai_read_allowed: true, ai_configurable: true },
    { id: 'f-notice', name: '사내공지', group: 'custom', role: 'custom', icon: 'folder', ai_read_allowed: true, ai_configurable: true },
    { id: 'f-spam', name: '스팸메일함', group: 'system', role: 'spam', icon: 'shield-alert', ai_read_allowed: false, ai_configurable: true, can_empty: true },
    { id: 'f-trash', name: '휴지통', group: 'system', role: 'trash', icon: 'trash', ai_read_allowed: false, ai_configurable: true, can_empty: true }
  ];

  const LONG_HTML_MAINTENANCE_PLAN = `
    <div class="mh-doc">
      <div class="mh-banner">
        <span class="mh-tag mh-tag-warn">승인 검토 요청</span>
        <span class="mh-doc-id">문서번호: PT-2026-Q4-018</span>
      </div>
      <p>강승우 수석님, 안녕하세요. 생산기술본부 자동화설비팀 김도현입니다.</p>
      <p>다음 주 <strong>12월 26일(토) ~ 27일(일)</strong> 예정된 <strong>3공장 자동화 라인 Q4 정기 예방정비 및 B-04 서보모터·PLC 일괄 교체</strong> 최종 실행계획서와 소요 예산안을 송부드립니다. 지난 1차 검토에서 지적해 주신 <em>우회 컨베이어 부하 분산</em>과 <em>열화상 이상 개소(#2 인버터 단자) 동시 보수</em> 항목을 반영하였습니다.</p>
      <h4>1. 라인별 점검 일정 및 예상 정지시간</h4>
      <div class="mh-table-wrap">
        <table class="mh-table">
          <thead>
            <tr><th>대상 구역</th><th>작업 일정</th><th>정지시간</th><th>담당 파트</th><th>리스크</th></tr>
          </thead>
          <tbody>
            <tr><td><strong>A라인</strong> · 고속 이송부</td><td class="num">12/26 08:00~12:00</td><td class="num">4.0h</td><td>설비보전 1파트</td><td><span class="mh-pill mh-ok">낮음</span></td></tr>
            <tr><td><strong>B라인</strong> · B-04 서보/PLC</td><td class="num">12/26 09:00~17:00</td><td class="num">8.0h</td><td>자동화설비팀 + 외주</td><td><span class="mh-pill mh-warn">중점관리</span></td></tr>
            <tr><td><strong>B라인</strong> · #2 인버터 단자</td><td class="num">12/26 13:00~15:30</td><td class="num">병행</td><td>전기계장파트</td><td><span class="mh-pill mh-fail">열화상 68.4°C</span></td></tr>
            <tr><td><strong>C라인</strong> · 비전검사 캘리브레이션</td><td class="num">12/27 09:00~13:00</td><td class="num">4.0h</td><td>신뢰성검증팀</td><td><span class="mh-pill mh-ok">낮음</span></td></tr>
            <tr><td><strong>포장동</strong> · 팔레타이저 펌웨어</td><td class="num">12/27 14:00~16:30</td><td class="num">2.5h</td><td>IT인프라·설비 합동</td><td><span class="mh-pill mh-info">사전백업</span></td></tr>
          </tbody>
        </table>
      </div>
      <h4>2. 주요 기술 검토 확인사항</h4>
      <ul>
        <li><strong>LOTO(잠금·표지) 절차 준수:</strong> B-04 서보 제어반 전원 격리 후 환경안전팀 윤하늘 대리 입회 하에 잔류전압 0V 확인 서명을 완료해야 작업 개시합니다.</li>
        <li><strong>PLC 래더 로직 롤백 기준:</strong> 신규 펌웨어(v4.12) 적용 후 드라이런 30사이클 내 <code>CycleTime &gt; 1.85s</code> 또는 엔코더 지터가 <code>±0.03mm</code>를 초과하면 즉시 기존 v4.08 이미지로 복구합니다.</li>
        <li><strong>예비 부품 수급:</strong> 미쓰비시FA 측 서보 앰프(MR-J5-200G) 2대와 커넥터 하네스 세트는 어제 오후 3공장 자재창고 입고 검수를 마쳤습니다.</li>
        <li><strong>인버터 단자 발열 해소:</strong> 압착 단자 재시공 및 냉각팬 교체 후 48시간 부하 운전 시 열화상 재촬영 결과를 월요일 오전까지 공유합니다.</li>
      </ul>
      <h4>3. 소요 예산 요약 (단위: 만원)</h4>
      <div class="mh-kpi-row">
        <div class="mh-kpi"><span>교체 자재비</span><strong class="num">1,840</strong><small>승인 예산 내 (잔액 350)</small></div>
        <div class="mh-kpi"><span>외주 엔지니어링</span><strong class="num">620</strong><small>휴일 할증 포함 견적</small></div>
        <div class="mh-kpi"><span>긴급 예비품</span><strong class="num">380</strong><small>재고 2식 확보</small></div>
        <div class="mh-kpi"><span>합계</span><strong class="num accent">2,840</strong><small>전년 Q4 대비 -6.2%</small></div>
      </div>
      <p>금일 <strong>오후 5시까지</strong> 검토 의견 및 일정 확정 회신 주시면, 내일 오전 본부장님 최종 결재 상신 후 현장 공지하겠습니다.</p>
      <div class="mh-sig">
        <strong>김도현</strong> 팀장 · 생산기술본부 자동화설비팀<br>
        <span>Tel. 031-8040-3102 · dh.kim@hanbit-tech.co.kr</span>
      </div>
    </div>
  `;

  const LONG_HTML_REPLY_LEE = `
    <div class="mh-doc">
      <p>강승우 수석님, 김도현 팀장님 안녕하세요. 3공장 설비보전파트 이정훈입니다.</p>
      <p>전달주신 계획서 기준 현장 사전점검을 완료했고, 아래 <strong>3가지 현장 보완 의견</strong>을 공유드립니다. 특히 B라인 인버터 단자 발열 건은 어제 야간 피크 부하 시 <strong>68.4°C</strong>까지 상승하여 이번 주말 교체 시 단자대 블록 자체를 신품으로 교체하는 것이 안전합니다.</p>
      <div class="mh-callout">
        <strong>현장 확인 포인트:</strong> B라인 우회 컨베이어(3구간 연계)는 12/25(금) 22:30 야간교대 직후 30분간 무부하 시운전을 마친 뒤, 토요일 08:30부터 실부하 40% 모드로 전환할 예정입니다.
      </div>
      <h4>현장 준비 체크리스트</h4>
      <div class="mh-table-wrap">
        <table class="mh-table">
          <thead><tr><th>점검 항목</th><th>현재 상태</th><th>비고</th></tr></thead>
          <tbody>
            <tr><td>서보 앰프 MR-J5-200G 2대 입고</td><td><span class="mh-pill mh-ok">완료</span></td><td>3공장 B창고 랙 #14 보관</td></tr>
            <tr><td>단자대 블록 예비품(60A) 추가 발주</td><td><span class="mh-pill mh-warn">금일 16시 도착</span></td><td>구매팀 정민수 과장님 긴급 배송 확인</td></tr>
            <tr><td>LOTO 자물쇠 및 차단표지 12세트</td><td><span class="mh-pill mh-ok">완료</span></td><td>EHS파트 윤하늘 대리 확인 완료</td></tr>
            <tr><td>PLC v4.08 백업 스냅샷 검증</td><td><span class="mh-pill mh-ok">완료</span></td><td>MD5 체크섬 일치 확인</td></tr>
          </tbody>
        </table>
      </div>
      <p>토요일 09:00 작업 개시 전 08:20에 3공장 회의실에서 15분 TBM(작업 전 안전점검회의)을 진행하고자 합니다. 수석님께서 일정과 예산 승인 회신 주시면 바로 현장 반장님들께 교대 근무표를 배포하겠습니다.</p>
    </div>
  `;

  const LONG_HTML_QUALITY_AUDIT = `
    <div class="mh-doc">
      <div class="mh-banner">
        <span class="mh-tag mh-tag-info">품질 신뢰성 리포트</span>
        <span class="mh-doc-id">QA-2026-1221-R2</span>
      </div>
      <p>안녕하세요, 신뢰성검증팀 최유진입니다.</p>
      <p>2026년 4분기 <strong>신규 비전검사 알고리즘(v3.4) 필드 검증 결과</strong> 및 오검출(False Reject) 원인 분석 보고서를 공유드립니다. 지난주 14일간 3공장 C라인에서 420,000개 샘플을 대상으로 병행 수집한 데이터입니다.</p>
      <h4>1. 버전별 검출 성능 비교</h4>
      <div class="mh-table-wrap">
        <table class="mh-table">
          <thead><tr><th>지표</th><th>기존 v3.1</th><th>신규 v3.4</th><th>개선폭</th><th>판정</th></tr></thead>
          <tbody>
            <tr><td>미검출률 (Escape Rate)</td><td class="num">0.042%</td><td class="num">0.008%</td><td class="num ok">-81.0%</td><td><span class="mh-pill mh-ok">적합</span></td></tr>
            <tr><td>과검출률 (False Reject)</td><td class="num">1.85%</td><td class="num">0.64%</td><td class="num ok">-65.4%</td><td><span class="mh-pill mh-ok">적합</span></td></tr>
            <tr><td>평균 추론 지연 (p95)</td><td class="num">18.4 ms</td><td class="num">14.2 ms</td><td class="num ok">-4.2 ms</td><td><span class="mh-pill mh-ok">적합</span></td></tr>
            <tr><td>조명 편차 민감도 (야간)</td><td class="num">중간</td><td class="num">경미</td><td class="num">보정 적용</td><td><span class="mh-pill mh-warn">추가 관찰</span></td></tr>
          </tbody>
        </table>
      </div>
      <h4>2. 잔여 이슈 및 조치 계획</h4>
      <ul>
        <li><strong>야간 외광 유입 구간 보정:</strong> C라인 북측 출입문 개폐 시 조도 편차가 ±120 Lux 발생하는 구간이 확인되어, 12/27 정기점검 시 차광 후드 2개소 설치를 병행 요청드립니다.</li>
        <li><strong>로그 보관 정책:</strong> 오검출 원본 이미지 보존 기간을 기존 14일에서 30일로 늘릴 경우 NAS 스토리지가 주당 180GB 추가 소요됩니다. IT인프라팀과 용량 증설 일정을 협의 중입니다.</li>
        <li><strong>전 라인 확대 일정:</strong> C라인 2주 안정화 후 2027년 1월 2주차에 A·D라인 순차 배포 예정입니다.</li>
      </ul>
      <p>차광 후드 설치 일정에 이견 없으시면 이번 주 점검 목록에 포함하겠습니다.</p>
    </div>
  `;

  const LONG_HTML_SECURITY_NOTICE = `
    <div class="mh-doc">
      <div class="mh-banner">
        <span class="mh-tag mh-tag-fail">보안 필수 조치</span>
        <span class="mh-doc-id">SEC-2026-12-09</span>
      </div>
      <p>임직원 여러분 안녕하세요, IT인프라팀 보안운영파트 한지민입니다.</p>
      <p>연말 외부 파트너사 사칭 스피어피싱 메일이 증가함에 따라 <strong>그룹웨어 메일 외부 이미지 자동 차단 정책</strong> 및 <strong>원격 VPN 인증서 갱신</strong> 일정을 안내드립니다.</p>
      <h4>1. 변경되는 메일 보안 정책 (12/23 00:00 적용)</h4>
      <div class="mh-table-wrap">
        <table class="mh-table">
          <thead><tr><th>항목</th><th>기존 정책</th><th>변경 정책</th><th>영향도</th></tr></thead>
          <tbody>
            <tr><td>외부 추적 픽셀·원격 이미지</td><td>일부 자동 로드</td><td><strong>전면 기본 차단</strong> (수동 보기 허용)</td><td><span class="mh-pill mh-info">권장</span></td></tr>
            <tr><td>실행 가능 첨부(.zip 내 .exe/.js)</td><td>경고 배너 표시</td><td>게이트웨이 자동 격리</td><td><span class="mh-pill mh-warn">검역 요청 필요</span></td></tr>
            <tr><td>AI 에이전트 메일함 접근</td><td>미정의</td><td><strong>폴더 단위 opt-in + 작성창 기본 비공개</strong></td><td><span class="mh-pill mh-ok">신규</span></td></tr>
          </tbody>
        </table>
      </div>
      <h4>2. VPN 클라이언트 인증서 갱신 방법</h4>
      <ol>
        <li>사내 포털 &gt; 보안센터 &gt; <code>인증서 재발급</code> 메뉴에서 2027년 신규 프로파일을 다운로드합니다.</li>
        <li>기존 인증서는 <strong>2026년 12월 31일 23:59</strong> 자동 만료되며, 미갱신 시 1월 2일 출근 시점부터 사외 접속이 차단됩니다.</li>
        <li>설비 제어망(OT) 점프호스트 계정은 별도 2FA 하드웨어 토큰 재등록이 필요합니다.</li>
      </ol>
      <p>문의사항은 IT 헬프데스크(내선 1109) 또는 보안운영파트 메일로 연락 바랍니다.</p>
    </div>
  `;

  function simpleHtml(paragraphs, bullets) {
    let html = '<div class="mh-doc">';
    for (const p of paragraphs) html += `<p>${p}</p>`;
    if (bullets && bullets.length) {
      html += '<ul>' + bullets.map(b => `<li>${b}</li>`).join('') + '</ul>';
    }
    html += '</div>';
    return html;
  }

  function escapeHtml(str) {
    return String(str ?? '')
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;');
  }

  function plainTextToHtml(text) {
    const clean = String(text || '').trim();
    if (!clean) return '<div class="mh-doc"><p style="color:var(--wb-muted-fg)">(본문 없음)</p></div>';
    const blocks = clean.split(/\n{2,}/);
    return '<div class="mh-doc">' + blocks.map(b => `<p>${escapeHtml(b).replace(/\n/g, '<br>')}</p>`).join('') + '</div>';
  }

  function parseAddrList(str) {
    return String(str || '').split(',').map(s => s.trim()).filter(Boolean);
  }

  function computeAddrDiff(oldStr, newStr) {
    const oldArr = parseAddrList(oldStr);
    const newArr = parseAddrList(newStr);
    const oldSet = new Set(oldArr);
    const newSet = new Set(newArr);
    return {
      added: newArr.filter(x => !oldSet.has(x)),
      removed: oldArr.filter(x => !newSet.has(x))
    };
  }

  const BASE_NOW = new Date('2026-12-21T16:15:00+09:00').getTime();
  const MIN = 60 * 1000;
  const HOUR = 60 * MIN;
  const DAY = 24 * HOUR;

  function makeDraftThread({
    id,
    origin = 'human',
    aiLinked = false,
    tabOpen = true,
    hasNoticeDot = false,
    aiGeneratedBanner = false,
    aiExcludedManual = false,
    replyThreadId = null,
    isSelfMail = false,
    to = '',
    cc = '',
    bcc = '',
    subject = '',
    body = '',
    attachments = [],
    undoStack = [],
    pendingAiDiff = null,
    ts = BASE_NOW
  }) {
    const subj = String(subject || '').trim() || '(제목 없음)';
    const snippet = String(body || '').trim().replace(/\s+/g, ' ').slice(0, 100) || '(내용 없음)';
    const toList = parseAddrList(to);
    const ccList = parseAddrList(cc);
    return {
      id,
      folderId: 'f-drafts',
      labels: [],
      subject: subj,
      starred: false,
      unread: false,
      replied: false,
      isDraft: true,
      sizeKb: Math.max(12, Math.round(String(body || '').length / 36) + attachments.reduce((s, a) => s + a.sizeKb, 0)),
      draftMeta: {
        origin,
        aiLinked,
        tabOpen,
        hasNoticeDot,
        aiGeneratedBanner,
        aiExcludedManual,
        replyThreadId,
        isSelfMail,
        to,
        cc,
        bcc,
        subject,
        body,
        attachments: JSON.parse(JSON.stringify(attachments)),
        undoStack: JSON.parse(JSON.stringify(undoStack)),
        pendingAiDiff: pendingAiDiff ? JSON.parse(JSON.stringify(pendingAiDiff)) : null,
        updatedAt: ts
      },
      messages: [
        {
          id: 'm-' + id,
          depth: 0,
          from: { name: SELF_USER.name, email: SELF_USER.email, initials: SELF_USER.initials, dept: SELF_USER.dept },
          to: toList.length ? toList : ['(수신자 미지정)'],
          cc: ccList,
          ts,
          snippet,
          html: plainTextToHtml(body),
          attachments: JSON.parse(JSON.stringify(attachments)),
          blockedImages: []
        }
      ]
    };
  }

  function syncDraftThreadMessage(t) {
    const dm = t.draftMeta;
    t.subject = String(dm.subject || '').trim() || '(제목 없음)';
    t.sizeKb = Math.max(12, Math.round(String(dm.body || '').length / 36) + (dm.attachments || []).reduce((s, a) => s + a.sizeKb, 0));
    const m = t.messages[0];
    const toList = parseAddrList(dm.to);
    m.to = toList.length ? toList : ['(수신자 미지정)'];
    m.cc = parseAddrList(dm.cc);
    m.ts = dm.updatedAt;
    m.snippet = String(dm.body || '').trim().replace(/\s+/g, ' ').slice(0, 100) || '(내용 없음)';
    m.html = plainTextToHtml(dm.body);
    m.attachments = JSON.parse(JSON.stringify(dm.attachments || []));
  }

  function makeSeedThreads() {
    const threads = [
      // 1. Default Selected Thread — 4 messages deep, long HTML + blocked images + attachments
      {
        id: 't-1001',
        folderId: 'f-inbox',
        labels: ['f-proj'],
        subject: '[긴급 검토] 2026 Q4 3공장 자동화 설비 정기점검 일정 및 예산 승인 요청',
        starred: true,
        unread: true,
        replied: false,
        sizeKb: 1482,
        messages: [
          {
            id: 'm-1001-1',
            depth: 0,
            from: { name: '오태성 상무', email: 'ts.oh@hanbit-tech.co.kr', initials: '오태', dept: '생산기술본부' },
            to: ['김도현 <dh.kim@hanbit-tech.co.kr>', '강승우 <kang.sw@hanbit-tech.co.kr>'],
            cc: ['정민수 <ms.jung@hanbit-tech.co.kr>'],
            ts: BASE_NOW - 2 * DAY - 5 * HOUR,
            snippet: '연말 납기 영향 최소화할 수 있도록 3공장 Q4 예방정비 일정을 12월 마지막 주말 기준으로 조율해 주세요.',
            html: simpleHtml([
              '김도현 팀장, 강승우 수석 수고 많습니다.',
              '12월 마지막 주 고객사 긴급 출하 물량이 반영되어 평일 라인 정지가 어려운 상황입니다. <strong>12/26~27 주말 기준</strong>으로 3공장 정기점검 및 B라인 서보 교체 일정을 재수립하고, 예산은 기존 승인 범위(3,000만원 이내)에서 정리해 주세요.'
            ], [
              'B라인 서보모터·PLC 교체 시 우회 버퍼 가동 가능 여부 확인',
              '열화상 진단에서 올라온 인버터 단자 발열 건 동시 조치 포함'
            ]),
            attachments: [],
            blockedImages: []
          },
          {
            id: 'm-1001-2',
            depth: 1,
            from: { name: '박서연 책임연구원', email: 'sy.park@hanbit-tech.co.kr', initials: '박서', dept: '자동화설비팀' },
            to: ['김도현 <dh.kim@hanbit-tech.co.kr>', '강승우 <kang.sw@hanbit-tech.co.kr>'],
            cc: ['이정훈 <jh.lee@hanbit-tech.co.kr>', '정민수 <ms.jung@hanbit-tech.co.kr>'],
            ts: BASE_NOW - 1 * DAY - 3 * HOUR,
            snippet: '미쓰비시FA 기술지원팀과 주말 엔지니어 2명 투입 및 MR-J5-200G 2대 선입고 확약 받았습니다.',
            html: simpleHtml([
              '안녕하세요, 박서연입니다. 오태성 상무님 지시사항 기준으로 외주 파트너사 및 자재 수급 일정을 확인했습니다.',
              '미쓰비시FA 송재원 매니저님과 통화 완료했으며, 토요일 09시 현장 투입 및 신규 펌웨어 v4.12 사전 테스트 시나리오 합의했습니다.'
            ]),
            quoted: '오태성 상무 (2026-12-19 10:50): 12/26~27 주말 기준으로 3공장 정기점검 및 B라인 서보 교체 일정을 재수립해 주세요...',
            attachments: [
              { id: 'att-1', name: '미쓰비시FA_주말투입_확약서.pdf', sizeKb: 312, mime: 'application/pdf' }
            ],
            blockedImages: []
          },
          {
            id: 'm-1001-3',
            depth: 1,
            from: { name: '김도현 팀장', email: 'dh.kim@hanbit-tech.co.kr', initials: '김도', dept: '자동화설비팀' },
            to: ['강승우 <kang.sw@hanbit-tech.co.kr>'],
            cc: ['오태성 <ts.oh@hanbit-tech.co.kr>', '박서연 <sy.park@hanbit-tech.co.kr>', '이정훈 <jh.lee@hanbit-tech.co.kr>', '정민수 <ms.jung@hanbit-tech.co.kr>'],
            ts: BASE_NOW - 2 * HOUR - 18 * MIN,
            snippet: '12/26~27 3공장 정기 예방정비 및 B-04 서보·PLC 교체 최종 실행계획서와 소요 예산안(2,840만원) 송부드립니다.',
            html: LONG_HTML_MAINTENANCE_PLAN,
            quoted: '박서연 책임연구원 (2026-12-20 12:45): 미쓰비시FA 기술지원팀과 주말 엔지니어 2명 투입 및 MR-J5-200G 2대 선입고 확약 받았습니다...',
            attachments: [
              { id: 'att-2', name: 'Q4_설비점검_일정표.xlsx', sizeKb: 248, mime: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet' },
              { id: 'att-3', name: '검토의견서_v2.pdf', sizeKb: 1228, mime: 'application/pdf' }
            ],
            blockedImages: [
              { id: 'img-kpi', label: '3공장 라인별 OEE 및 예방정비 추이 차트', uri: INLINE_IMAGES.kpiChart },
              { id: 'img-layout', label: 'B라인 서보·PLC 교체 구간 블록도', uri: INLINE_IMAGES.layoutDiagram }
            ]
          },
          {
            id: 'm-1001-4',
            depth: 2,
            from: { name: '이정훈 선임', email: 'jh.lee@hanbit-tech.co.kr', initials: '이정', dept: '3공장 설비보전파트' },
            to: ['강승우 <kang.sw@hanbit-tech.co.kr>', '김도현 <dh.kim@hanbit-tech.co.kr>'],
            cc: ['박서연 <sy.park@hanbit-tech.co.kr>', '윤하늘 <hn.yoon@hanbit-tech.co.kr>'],
            ts: BASE_NOW - 14 * MIN,
            snippet: '현장 사전점검 완료했습니다. B라인 인버터 단자대(68.4°C) 신품 교체 포함 3가지 보완 의견 공유드립니다.',
            html: LONG_HTML_REPLY_LEE,
            quoted: '김도현 팀장 (오늘 13:57): 금일 오후 5시까지 검토 의견 및 일정 확정 회신 주시면, 내일 오전 본부장님 최종 결재 상신 후 현장 공지하겠습니다...',
            attachments: [
              { id: 'att-4', name: '열화상_진단결과_B라인.png', sizeKb: 840, mime: 'image/png' }
            ],
            blockedImages: [
              { id: 'img-thermal', label: '열화상 진단 요약 — 인버터 단자 #2 (68.4°C)', uri: INLINE_IMAGES.thermalMap }
            ]
          }
        ]
      },

      // 2. Long Quality Audit Report
      {
        id: 't-1002',
        folderId: 'f-inbox',
        labels: ['f-proj'],
        subject: '3공장 C라인 비전검사 알고리즘 v3.4 필드 검증 결과 및 차광 후드 설치 요청',
        starred: true,
        unread: true,
        replied: false,
        sizeKb: 964,
        messages: [
          {
            id: 'm-1002-1',
            depth: 0,
            from: { name: '최유진 차장', email: 'yj.choi@hanbit-tech.co.kr', initials: '최유', dept: '품질경영실' },
            to: ['강승우 <kang.sw@hanbit-tech.co.kr>'],
            cc: ['김도현 <dh.kim@hanbit-tech.co.kr>', '한지민 <jm.han@hanbit-tech.co.kr>'],
            ts: BASE_NOW - 1 * HOUR - 5 * MIN,
            snippet: '42만 샘플 검증 결과 미검출률 -81%, 과검출률 -65.4% 개선 확인. 12/27 점검 시 차광 후드 2개소 설치 요청드립니다.',
            html: LONG_HTML_QUALITY_AUDIT,
            attachments: [
              { id: 'att-5', name: 'C라인_비전검사_v3.4_검증리포트.pdf', sizeKb: 940, mime: 'application/pdf' }
            ],
            blockedImages: [
              { id: 'img-budget', label: 'Q4 설비 보전 및 품질개선 예산 집행 현황', uri: INLINE_IMAGES.budgetChart }
            ]
          }
        ]
      },

      // 3. Long Security Policy Notice
      {
        id: 't-1003',
        folderId: 'f-inbox',
        labels: ['f-notice'],
        subject: '[필독] 그룹웨어 외부 이미지 차단 강화 및 2027 VPN 인증서 갱신 안내 (12/31 마감)',
        starred: false,
        unread: true,
        replied: false,
        sizeKb: 128,
        messages: [
          {
            id: 'm-1003-1',
            depth: 0,
            from: { name: '한지민 파트장', email: 'jm.han@hanbit-tech.co.kr', initials: '한지', dept: 'IT인프라팀' },
            to: ['전 임직원 <all@hanbit-tech.co.kr>'],
            cc: [],
            ts: BASE_NOW - 3 * HOUR - 22 * MIN,
            snippet: '12/23부터 외부 추적 픽셀·이미지가 기본 차단되며, 기존 VPN 인증서는 12/31 만료 예정입니다.',
            html: LONG_HTML_SECURITY_NOTICE,
            attachments: [
              { id: 'att-6', name: 'VPN_인증서_갱신가이드_2027.pdf', sizeKb: 112, mime: 'application/pdf' }
            ],
            blockedImages: []
          }
        ]
      },

      // 4. Multi-message Vendor Support
      {
        id: 't-1004',
        folderId: 'f-inbox',
        labels: ['f-support'],
        subject: 'Re: [기술지원] MR-J5-200G 펌웨어 v4.12 릴리스 노트 및 튜닝 파라미터 문의',
        starred: false,
        unread: false,
        replied: true,
        sizeKb: 412,
        messages: [
          {
            id: 'm-1004-1',
            depth: 0,
            from: { name: '강승우', email: SELF_USER.email, initials: '강승', dept: '자동화설비팀' },
            to: ['송재원 <jw.song@mfa-partner.co.kr>'],
            cc: ['박서연 <sy.park@hanbit-tech.co.kr>'],
            ts: BASE_NOW - 1 * DAY - 6 * HOUR,
            snippet: 'v4.12 업데이트 시 기존 진동억제 필터 파라미터(PB13~PB16) 호환 여부 확인 부탁드립니다.',
            html: simpleHtml([
              '송재원 매니저님 안녕하세요, 한빛테크놀로지 강승우입니다.',
              '이번 주말 3공장 B라인 서보 앰프 교체 건과 관련하여 v4.12 펌웨어 적용 시 기존 진동억제 필터 파라미터(PB13~PB16)를 그대로 마이그레이션할 수 있는지 확인 부탁드립니다.'
            ]),
            attachments: [],
            blockedImages: []
          },
          {
            id: 'm-1004-2',
            depth: 1,
            from: { name: '송재원 수석매니저', email: 'jw.song@mfa-partner.co.kr', initials: '송재', dept: '미쓰비시FA 기술지원' },
            to: ['강승우 <kang.sw@hanbit-tech.co.kr>'],
            cc: ['박서연 <sy.park@hanbit-tech.co.kr>'],
            ts: BASE_NOW - 4 * HOUR - 10 * MIN,
            snippet: 'PB13~PB16 100% 하위 호환되며, 엔코더 노이즈 필터만 권장 기본값(3) 적용을 권고드립니다.',
            html: simpleHtml([
              '강승우 수석님 안녕하세요, 미쓰비시FA 송재원입니다.',
              '문의주신 PB13~PB16 진동억제 파라미터는 v4.12에서 100% 하위 호환됩니다. 다만 고속 감속 구간 엔코더 지터 억제를 위해 <code>PF24</code> 값을 권장 기본값 <strong>3</strong>으로 설정하시면 안정성이 더욱 높아집니다.'
            ]),
            quoted: '강승우 (어제 10:15): v4.12 펌웨어 적용 시 기존 진동억제 필터 파라미터(PB13~PB16)를 그대로 마이그레이션할 수 있는지...',
            attachments: [
              { id: 'att-7', name: 'MR-J5_v4.12_ReleaseNotes_KR.pdf', sizeKb: 396, mime: 'application/pdf' }
            ],
            blockedImages: []
          }
        ]
      },

      // 5. Purchase / Budget
      {
        id: 't-1005',
        folderId: 'f-inbox',
        labels: ['f-proj'],
        subject: '3공장 B라인 단자대 블록(60A) 긴급 발주 입고 예정 안내',
        starred: false,
        unread: true,
        replied: false,
        sizeKb: 64,
        messages: [
          {
            id: 'm-1005-1',
            depth: 0,
            from: { name: '정민수 과장', email: 'ms.jung@hanbit-tech.co.kr', initials: '정민', dept: '구매·재무팀' },
            to: ['강승우 <kang.sw@hanbit-tech.co.kr>', '이정훈 <jh.lee@hanbit-tech.co.kr>'],
            cc: ['김도현 <dh.kim@hanbit-tech.co.kr>'],
            ts: BASE_NOW - 48 * MIN,
            snippet: '요청하신 60A 세라믹 단자대 블록 4세트 퀵배송 출발했으며 금일 16:00 전 3공장 도착 예정입니다.',
            html: simpleHtml([
              '강승우 수석님, 이정훈 선임님 안녕하세요. 설비구매파트 정민수입니다.',
              '오전 요청하신 <strong>60A 고내열 세라믹 단자대 블록 4세트</strong>가 협력사 출고되어 금일 15:40~16:00 사이 3공장 정문 경비실로 도착 예정입니다.',
              '인수 확인서 서명 후 ERP 입고 번호(PO-2612-8841)만 회신 부탁드립니다.'
            ]),
            attachments: [
              { id: 'att-8', name: '발주서_PO-2612-8841.pdf', sizeKb: 58, mime: 'application/pdf' }
            ],
            blockedImages: []
          }
        ]
      },

      // 6. EHS Safety Check
      {
        id: 't-1006',
        folderId: 'f-inbox',
        labels: ['f-proj'],
        subject: '12/26(토) 3공장 고압 제어반 LOTO 작업허가서 사전 검토 완료',
        starred: false,
        unread: false,
        replied: true,
        sizeKb: 185,
        messages: [
          {
            id: 'm-1006-1',
            depth: 0,
            from: { name: '윤하늘 대리', email: 'hn.yoon@hanbit-tech.co.kr', initials: '윤하', dept: '환경안전팀' },
            to: ['강승우 <kang.sw@hanbit-tech.co.kr>', '이정훈 <jh.lee@hanbit-tech.co.kr>'],
            cc: ['김도현 <dh.kim@hanbit-tech.co.kr>'],
            ts: BASE_NOW - 5 * HOUR - 30 * MIN,
            snippet: '전기 작업허가서(LOTO #B04-2612) 사전 검토 완료했습니다. 외주 인원 안전교육 수료증만 금요일 오전까지 첨부 부탁드립니다.',
            html: simpleHtml([
              '안녕하세요, 환경안전팀 윤하늘입니다.',
              '제출해 주신 12/26(토) 3공장 B라인 서보/인버터 제어반 전기 작업허가서(<code>LOTO #B04-2612</code>) 검토를 마쳤습니다.',
              '외주 투입 인원 2명의 기초안전보건교육 이수증 사본만 12/25(금) 오전 11시 전까지 시스템 업로드 부탁드립니다.'
            ]),
            attachments: [
              { id: 'att-9', name: 'LOTO_작업허가서_B04-2612.pdf', sizeKb: 176, mime: 'application/pdf' }
            ],
            blockedImages: []
          }
        ]
      },

      // 7. Sent folder with read receipt
      {
        id: 't-2001',
        folderId: 'f-sent',
        labels: ['f-proj'],
        subject: '2027년 1분기 자동화 설비 투자 우선순위(안) 공유',
        starred: true,
        unread: false,
        replied: false,
        sizeKb: 620,
        readReceipt: { read: 3, total: 4, details: '오태성(읽음), 김도현(읽음), 정민수(읽음), 최유진(안읽음)' },
        messages: [
          {
            id: 'm-2001-1',
            depth: 0,
            from: { name: SELF_USER.name, email: SELF_USER.email, initials: SELF_USER.initials, dept: SELF_USER.dept },
            to: ['오태성 <ts.oh@hanbit-tech.co.kr>', '김도현 <dh.kim@hanbit-tech.co.kr>', '정민수 <ms.jung@hanbit-tech.co.kr>', '최유진 <yj.choi@hanbit-tech.co.kr>'],
            cc: [],
            ts: BASE_NOW - 3 * HOUR,
            snippet: '2027 Q1 설비 투자 후보 5건의 ROI 및 라인 정지 영향도 비교표를 정리하여 공유드립니다.',
            html: simpleHtml([
              '안녕하세요, 강승우입니다.',
              '2027년 1분기 설비 투자 심의위원회 상정용 <strong>자동화 설비 투자 우선순위(안)</strong>을 공유드립니다.'
            ], [
              '1순위: A·D라인 비전검사 v3.4 확대 적용 (ROI 9개월)',
              '2순위: 2공장 포장라인 협동로봇 2식 도입 (ROI 14개월)',
              '3순위: 3공장 통합 SCADA 대시보드 고도화'
            ]),
            attachments: [
              { id: 'att-10', name: '2027_Q1_설비투자_우선순위안.pptx', sizeKb: 612, mime: 'application/vnd.openxmlformats-officedocument.presentationml.presentation' }
            ],
            blockedImages: []
          }
        ]
      },

      {
        id: 't-2002',
        folderId: 'f-sent',
        labels: [],
        subject: 'Re: 주간 생산기술 회의록 (12월 3주차) 검토 의견',
        starred: false,
        unread: false,
        replied: false,
        sizeKb: 44,
        readReceipt: { read: 2, total: 2, details: '김도현(읽음), 박서연(읽음)' },
        messages: [
          {
            id: 'm-2002-1',
            depth: 0,
            from: { name: SELF_USER.name, email: SELF_USER.email, initials: SELF_USER.initials, dept: SELF_USER.dept },
            to: ['김도현 <dh.kim@hanbit-tech.co.kr>', '박서연 <sy.park@hanbit-tech.co.kr>'],
            cc: [],
            ts: BASE_NOW - 1 * DAY - 2 * HOUR,
            snippet: '회의록 3번 항목 납기 기준일을 12/28(월) 오전으로 수정 반영하면 좋겠습니다.',
            html: simpleHtml(['박서연 책임님, 회의록 깔끔하게 정리해 주셔서 감사합니다. 3번 항목(열화상 재측정 보고) 기한만 12/28(월) 오전 10시로 수정해 주시면 완벽합니다.']),
            attachments: [],
            blockedImages: []
          }
        ]
      },

      // 8. UNIFIED MULTI-DRAFTS (pre-seeded 2 OPEN tabs + 1 closed draft in 임시보관함)
      // Open Tab #1: Human-started draft (✎, 🔒 비공개 작성 by default)
      makeDraftThread({
        id: 't-3001',
        origin: 'human',
        aiLinked: false,
        tabOpen: true,
        hasNoticeDot: false,
        to: 'dh.kim@hanbit-tech.co.kr, ms.jung@hanbit-tech.co.kr',
        cc: '',
        bcc: '',
        subject: '2027년 상반기 협력사 기술 평가표 초안',
        body:
          '김도현 팀장님, 정민수 과장님 안녕하세요.\n\n' +
          '내년 상반기 자동화 설비 협력사 기술 평가 항목 초안을 정리 중입니다.\n' +
          '현재 배점은 납기 준수율 30%, 현장 대응력 35%, 단가 경쟁력 20%, 보안/안전 15%로 잡았습니다.\n\n' +
          '추가 반영할 지표나 조정 의견 있으시면 편하게 회신 부탁드립니다.',
        ts: BASE_NOW - 42 * MIN
      }),

      // Open Tab #2: AI-initiated draft (✦, 🔗 현재 세션과 공동 작성 중, subtle dot)
      makeDraftThread({
        id: 't-3003',
        origin: 'ai',
        aiLinked: true,
        tabOpen: true,
        hasNoticeDot: true,
        aiGeneratedBanner: true,
        replyThreadId: 't-1001',
        to: 'dh.kim@hanbit-tech.co.kr, jh.lee@hanbit-tech.co.kr',
        cc: 'ts.oh@hanbit-tech.co.kr, sy.park@hanbit-tech.co.kr, ms.jung@hanbit-tech.co.kr, hn.yoon@hanbit-tech.co.kr',
        bcc: '',
        subject: 'Re: [긴급 검토] 2026 Q4 3공장 자동화 설비 정기점검 일정 및 예산 승인 요청',
        body:
          '김도현 팀장님, 이정훈 선임님 안녕하세요. 강승우입니다.\n\n' +
          '송부주신 12/26(토)~27(일) 3공장 Q4 정기점검 실행계획 및 예산안(2,840만원) 검토 완료했으며, 아래와 같이 최종 승인 회신드립니다.\n\n' +
          '1. 일정 및 예산: 12/26~27 주말 일정 및 총 예산 2,840만원 확정\n' +
          '2. 현장 보완 반영: B라인 #2 인버터 단자대(68.4°C) 60A 세라믹 블록 신품 교체 포함\n' +
          '3. 안전·품질 기준: 토요일 08:20 TBM 진행, LOTO(#B04-2612) 확인 후 작업 개시, PLC v4.12 드라이런 30사이클 기준 준수\n\n' +
          '내일 오전 본부장님 최종 결재 상신 및 현장 교대 근무표 배포 진행 부탁드립니다.\n감사합니다.',
        undoStack: [
          {
            to: 'dh.kim@hanbit-tech.co.kr, jh.lee@hanbit-tech.co.kr',
            cc: 'ts.oh@hanbit-tech.co.kr, sy.park@hanbit-tech.co.kr',
            bcc: '',
            subject: 'Re: [긴급 검토] 2026 Q4 3공장 자동화 설비 정기점검 일정 및 예산 승인 요청',
            body: '',
            label: '초안 생성 전(빈 본문)'
          }
        ],
        ts: BASE_NOW - 6 * MIN
      }),

      // Closed Draft in 임시보관함 (clicking inside 임시보관함 reopens it in the Bottom Draft Tab Strip!)
      makeDraftThread({
        id: 't-3002',
        origin: 'human',
        aiLinked: false,
        tabOpen: false,
        hasNoticeDot: false,
        to: 'yj.choi@hanbit-tech.co.kr',
        cc: 'jh.lee@hanbit-tech.co.kr',
        bcc: '',
        subject: 'Re: 3공장 C라인 차광 후드 제작 사양 확인',
        body: '최유진 차장님 안녕하세요.\nC라인 북측 출입문 구간 차광 후드 치수(폭 620mm × 깊이 450mm, 무광 블랙 알루미늄 프로파일) 확인했습니다. 12/27 점검 시 설치 가능하도록 제작 요청하겠습니다.',
        ts: BASE_NOW - 2 * DAY
      }),

      // 9. Adapter-declared: 내게쓴메일함
      {
        id: 't-4001',
        folderId: 'f-self',
        labels: [],
        subject: '[내게쓰기] 3공장 PLC 파라미터 백업 체크섬 & 현장 메모',
        starred: true,
        unread: false,
        replied: false,
        sizeKb: 92,
        messages: [
          {
            id: 'm-4001-1',
            depth: 0,
            from: { name: SELF_USER.name, email: SELF_USER.email, initials: SELF_USER.initials, dept: SELF_USER.dept },
            to: ['강승우 <kang.sw@hanbit-tech.co.kr>'],
            cc: [],
            ts: BASE_NOW - 1 * DAY - 1 * HOUR,
            snippet: 'B-04 서보 튜닝 전 원본 백업 해시 및 현장 촬영 메모 보관.',
            html: simpleHtml(['<strong>빠른 메모:</strong> 토요일 작업 전 B-04 서보 v4.08 원본 백업 해시 <code>e8f3a1c9...72b0</code> 확인 완료. 작업 직후 드라이런 30사이클 로그 별도 저장할 것.']),
            attachments: [{ id: 'att-11', name: 'B04_PLC_v4.08_checksum.txt', sizeKb: 4, mime: 'text/plain' }],
            blockedImages: []
          }
        ]
      },

      // 10. Adapter-declared: 보낸승인메일함 (AI excluded by default)
      {
        id: 't-5001',
        folderId: 'f-approval',
        labels: [],
        subject: '[결재요청] 2026 Q4 자동화설비팀 외주 용역비(620만원) 집행 품의',
        starred: false,
        unread: false,
        replied: false,
        sizeKb: 340,
        messages: [
          {
            id: 'm-5001-1',
            depth: 0,
            from: { name: SELF_USER.name, email: SELF_USER.email, initials: SELF_USER.initials, dept: SELF_USER.dept },
            to: ['오태성 상무 <ts.oh@hanbit-tech.co.kr>'],
            cc: ['정민수 <ms.jung@hanbit-tech.co.kr>'],
            ts: BASE_NOW - 2 * DAY - 3 * HOUR,
            snippet: '미쓰비시FA 주말 현장 엔지니어링 외주 용역비 620만원(VAT 별도) 품의서 결재 상신 건입니다.',
            html: simpleHtml([
              '본 메일은 그룹웨어 <strong>보낸승인메일함</strong>(보안 결재 기안) 항목으로, 기본 정책상 <strong>AI 자동 읽기에서 제외</strong>되어 있습니다.',
              '필요 시 상단의 <code>현재 세션에 넘기기</code> 또는 <code>✦ AI 답장 초안</code> 버튼을 통해 1회 수동 전달 후 공동 작성 탭을 열 수 있습니다.',
              '결재 문서번호: <code>APR-2026-1219-044</code> · 상태: <strong>1차 결재 완료 (최종 대기)</strong>'
            ]),
            attachments: [{ id: 'att-12', name: '외주용역_집행품의서_APR-044.pdf', sizeKb: 325, mime: 'application/pdf' }],
            blockedImages: []
          }
        ]
      },

      {
        id: 't-5002',
        folderId: 'f-approval',
        labels: [],
        subject: '[결재완료] 3공장 B라인 예비 서보 앰프 2식 긴급 구매 승인',
        starred: false,
        unread: false,
        replied: false,
        sizeKb: 218,
        messages: [
          {
            id: 'm-5002-1',
            depth: 0,
            from: { name: SELF_USER.name, email: SELF_USER.email, initials: SELF_USER.initials, dept: SELF_USER.dept },
            to: ['오태성 상무 <ts.oh@hanbit-tech.co.kr>'],
            cc: [],
            ts: BASE_NOW - 5 * DAY,
            snippet: '긴급 예비품 MR-J5-200G 2식 구매 결재 최종 승인 완료 (발주 연계됨).',
            html: simpleHtml(['긴급 예비품 MR-J5-200G 2식 구매 품의가 최종 승인되어 구매팀 발주로 자동 연계되었습니다.']),
            attachments: [],
            blockedImages: []
          }
        ]
      },

      // 11. Spam & Trash
      {
        id: 't-6001',
        folderId: 'f-spam',
        labels: [],
        subject: '(광고) 연말 기업용 클라우드 스토리지 최대 70% 특가 프로모션 안내',
        starred: false,
        unread: true,
        replied: false,
        sizeKb: 51,
        messages: [
          {
            id: 'm-6001-1',
            depth: 0,
            from: { name: '클라우드세일즈', email: 'promo@external-mkt.example', initials: '광고', dept: '외부 발신' },
            to: ['강승우 <kang.sw@hanbit-tech.co.kr>'],
            cc: [],
            ts: BASE_NOW - 1 * DAY - 4 * HOUR,
            snippet: '지금 신청하시면 2027년 1분기 기업용 백업 스토리지를 최대 70% 할인된 가격에...',
            html: simpleHtml(['[스팸 필터 분류됨] 외부 마케팅 프로모션 메일입니다. 본 메일함은 AI 자동 읽기에서 제외됩니다.']),
            attachments: [],
            blockedImages: []
          }
        ]
      },
      {
        id: 't-6002',
        folderId: 'f-spam',
        labels: [],
        subject: '[긴급] 귀하의 메일함 용량이 99% 초과했습니다 — 즉시 비밀번호 확인',
        starred: false,
        unread: false,
        replied: false,
        sizeKb: 22,
        messages: [
          {
            id: 'm-6002-1',
            depth: 0,
            from: { name: 'Mail Admin (의심)', email: 'verify@fake-portal-check.example', initials: '주의', dept: '외부 발신' },
            to: ['강승우 <kang.sw@hanbit-tech.co.kr>'],
            cc: [],
            ts: BASE_NOW - 3 * DAY,
            snippet: '피싱 의심 링크가 차단되었습니다. 절대 링크를 클릭하지 마세요.',
            html: simpleHtml(['보안 게이트웨이가 피싱 의심 발신자로 자동 격리한 메일입니다.']),
            attachments: [],
            blockedImages: []
          }
        ]
      },
      {
        id: 't-7001',
        folderId: 'f-trash',
        labels: [],
        subject: 'Re: 12월 둘째 주 사내 구내식당 특식 설문조사',
        starred: false,
        unread: false,
        replied: false,
        sizeKb: 31,
        messages: [
          {
            id: 'm-7001-1',
            depth: 0,
            from: { name: '임채원 매니저', email: 'cw.lim@hanbit-tech.co.kr', initials: '임채', dept: '경영지원팀' },
            to: ['전 임직원 <all@hanbit-tech.co.kr>'],
            cc: [],
            ts: BASE_NOW - 8 * DAY,
            snippet: '연말 특식 메뉴 투표에 참여해 주셔서 감사합니다.',
            html: simpleHtml(['연말 특식 메뉴 투표가 마감되었습니다. 휴지통 보관 메일은 30일 후 자동 영구 삭제됩니다.']),
            attachments: [],
            blockedImages: []
          }
        ]
      }
    ];

    const extraTemplates = [
      { sender: DIRECTORY[1], subj: '2공장 협동로봇 그리퍼 내구시험 2차 데이터 정리', snip: '연속 50,000사이클 반복 정밀도 ±0.02mm 이내 유지 확인되었습니다.', label: 'f-proj', unread: true, star: false, att: '그리퍼_내구시험_2차.xlsx', kb: 295, hrs: 7 },
      { sender: DIRECTORY[9], subj: '[사내공지] 2026년 연말 종무식 및 1월 시무식 일정 안내', snip: '12월 31일(목) 오후 2시 본사 대강당 및 온라인 동시 생중계 예정입니다.', label: 'f-notice', unread: false, star: false, att: '', kb: 48, hrs: 11 },
      { sender: DIRECTORY[8], subj: '[기술지원] PLC Ethernet/IP 통신 타임아웃 트러블슈팅 가이드', snip: 'RPI 주기 20ms 이하 구간에서 스위치 IGMP Snooping 설정 점검표 공유드립니다.', label: 'f-support', unread: true, star: true, att: 'EthernetIP_튜닝가이드.pdf', kb: 540, hrs: 16 },
      { sender: DIRECTORY[2], subj: '3공장 A라인 컨베이어 벨트 장력 측정 결과 보고', snip: '금주 정기 순회점검 기준 A-02 구간 장력이 하한치 근접하여 주말 점검 시 재조정 예정입니다.', label: 'f-proj', unread: false, star: false, att: '', kb: 62, hrs: 22 },
      { sender: DIRECTORY[4], subj: '2026년 4분기 설비 유지보수 비용 마감 정산 요청 (12/28까지)', snip: '부서별 외주·자재 세금계산서 발행 누락 여부 확인 부탁드립니다.', label: '', unread: true, star: false, att: 'Q4_비용정산_체크리스트.xlsx', kb: 174, hrs: 28 },
      { sender: DIRECTORY[3], subj: 'ISO 9001 사후심사 설비 교정 성적서 보완 요청 건', snip: '토크렌치 3식 및 레이저 변위센서 2식의 2026년 교정 성적서 사본 제출 바랍니다.', label: 'f-proj', unread: false, star: true, att: '교정성적서_대상목록.xlsx', kb: 132, hrs: 35 },
      { sender: DIRECTORY[5], subj: '[공지] 12/27(일) 새벽 02:00~04:00 사내 ERP·MES DB 정기 패치', snip: '점검 시간 동안 MES 실적 조회 및 ERP 발주 화면 접속이 일시 중단됩니다.', label: 'f-notice', unread: false, star: false, att: '', kb: 39, hrs: 41 },
      { sender: DIRECTORY[0], subj: '주간 생산기술본부장 보고 자료 취합 요청 (금일 18시)', snip: '자동화설비팀 핵심 KPI 2장 슬라이드 업데이트 부탁드립니다.', label: 'f-proj', unread: false, star: false, att: '주간보고_템플릿_W51.pptx', kb: 820, hrs: 50 },
      { sender: DIRECTORY[7], subj: '동절기 공장 내 정전기 방지 및 접지저항 측정 일정 안내', snip: '12/23(수) 오전 10시부터 1·2·3공장 순차 측정 예정입니다.', label: 'f-notice', unread: false, star: false, att: '', kb: 51, hrs: 62 },
      { sender: DIRECTORY[1], subj: 'Re: 3공장 SCADA 알람 임계치 재설정(안) 공유', snip: '오경보 빈도가 높았던 공압 압력 저하 알람 지연시간을 1.5초 -> 3.0초로 조정했습니다.', label: 'f-support', unread: false, star: false, att: 'SCADA_알람임계치_v2.csv', kb: 84, hrs: 74 },
      { sender: DIRECTORY[6], subj: '2027년 생산기술본부 신년 전략 워크숍 어젠다 의견 수렴', snip: '스마트팩토리 무인화 로드맵 세션에서 자동화설비팀 발표 주제 1건 추천 바랍니다.', label: '', unread: false, star: true, att: '', kb: 43, hrs: 86 },
      { sender: DIRECTORY[4], subj: '예비품 창고 재고 실사 결과 및 안전재고 조정 안내', snip: '서보 드라이버·광전센서 등 핵심 품목 14종의 안전재고 기준을 상향 반영했습니다.', label: '', unread: false, star: false, att: '안전재고_조정내역.xlsx', kb: 215, hrs: 98 },
      { sender: DIRECTORY[8], subj: '[안내] 2027년 1분기 미쓰비시FA 정기 기술교육 일정', snip: 'MELSEC iQ-R 고급 모션제어 과정 선착순 접수 안내드립니다.', label: 'f-support', unread: false, star: false, att: '교육일정표_2027Q1.pdf', kb: 310, hrs: 112 },
      { sender: DIRECTORY[2], subj: '3공장 압축공기 드라이어 필터 교체 완료 보고', snip: '노점 온도 -42°C 정상 회복 확인했으며 필터 차압계 정상 수치입니다.', label: 'f-proj', unread: false, star: false, att: '', kb: 76, hrs: 126 },
      { sender: DIRECTORY[3], subj: '고객사 A사 라인 오딧 사전 대응 회의 소집 (12/24 14:00)', snip: '품질 이력 추적성(Lot Traceability) 시연 동선 최종 리허설 진행합니다.', label: 'f-proj', unread: false, star: false, att: 'A사_오딧_체크시트.pdf', kb: 445, hrs: 140 },
      { sender: DIRECTORY[9], subj: '[안내] 2026년 연말정산 사전 준비 및 간소화 서비스 일정', snip: '1월 15일 국세청 간소화 자료 오픈 전 부양가족 공제 요건을 미리 확인해 주세요.', label: 'f-notice', unread: false, star: false, att: '', kb: 54, hrs: 158 },
      { sender: DIRECTORY[5], subj: '사내 GitLab 러너 캐시 서버 증설 완료 안내', snip: '설비 펌웨어 CI 빌드 평균 소요시간이 6분 20초에서 2분 45초로 단축되었습니다.', label: 'f-support', unread: false, star: false, att: '', kb: 36, hrs: 175 },
      { sender: DIRECTORY[1], subj: '협동로봇 안전 펜스 레이저 스캐너 영역 설정 백업본', snip: '2공장 4호기 안전 구역(경고 1.5m / 정지 0.7m) 설정 파일 첨부드립니다.', label: 'f-proj', unread: false, star: false, att: 'Scanner_Zone_L2_04.zip', kb: 690, hrs: 192 },
      { sender: DIRECTORY[0], subj: '신입 엔지니어 OJT 멘토링 계획(1월 입사자) 확인 요청', snip: 'PLC 기초 및 설비 도면 해독 세션 담당자 배정표 검토 부탁드립니다.', label: '', unread: false, star: false, att: 'OJT_일정표.pdf', kb: 128, hrs: 210 },
      { sender: DIRECTORY[7], subj: '[EHS] 12월 무재해 450일 달성 감사 및 포상 안내', snip: '전 사업장 안전수칙 준수에 감사드리며 팀별 다과비가 지급될 예정입니다.', label: 'f-notice', unread: false, star: false, att: '', kb: 47, hrs: 228 },
      { sender: DIRECTORY[4], subj: '협력사 B사 단가 인하 협의 결과 공유 (공압 실린더류 -8%)', snip: '2027년 연간 단가 계약 갱신 완료되어 1월 발주분부터 자동 적용됩니다.', label: '', unread: false, star: false, att: '단가계약서_요약.pdf', kb: 162, hrs: 248 },
      { sender: DIRECTORY[2], subj: '3공장 포장동 바코드 스캐너 인식률 저하 조치 완료', snip: '렌즈 오염 제거 및 트리거 각도 5도 보정 후 인식률 99.94% 회복했습니다.', label: 'f-support', unread: false, star: false, att: '', kb: 58, hrs: 270 },
      { sender: DIRECTORY[3], subj: '신규 공급사 센서 샘플(50EA) 신뢰성 환경시험 착수 안내', snip: '고온고습(85°C/85%RH) 168시간 챔버 테스트를 금일 개시했습니다.', label: 'f-proj', unread: false, star: false, att: '', kb: 94, hrs: 295 },
      { sender: DIRECTORY[9], subj: '[복지] 2027년 1분기 사내 어학·자격증 지원 신청 접수', snip: '직무 관련 기술사·기사 자격증 응시료 및 교재비 지원 신청을 받습니다.', label: 'f-notice', unread: false, star: false, att: '', kb: 41, hrs: 320 }
    ];

    extraTemplates.forEach((item, idx) => {
      const id = 't-11' + String(idx + 10);
      const ts = BASE_NOW - item.hrs * HOUR - (idx * 7) * MIN;
      const attachments = item.att
        ? [{ id: 'att-e-' + idx, name: item.att, sizeKb: Math.max(18, item.kb - 12), mime: 'application/octet-stream' }]
        : [];
      const msgs = [
        {
          id: 'm-' + id + '-1',
          depth: 0,
          from: { name: `${item.sender.name} ${item.sender.title}`, email: item.sender.email, initials: item.sender.initials, dept: item.sender.dept },
          to: [`강승우 <${SELF_USER.email}>`],
          cc: idx % 3 === 0 ? ['김도현 <dh.kim@hanbit-tech.co.kr>'] : [],
          ts,
          snippet: item.snip,
          html: simpleHtml([
            `강승우 수석님 안녕하세요, ${item.sender.dept} ${item.sender.name}입니다.`,
            item.snip,
            '추가 확인이 필요하거나 일정 조정이 필요한 부분이 있으시면 언제든 회신 부탁드립니다.'
          ], idx % 2 === 0 ? [
            '관련 산출물은 사내 문서함 및 본 메일 첨부로 동시 공유되었습니다.',
            '다음 주 주간 점검 회의에서 후속 액션 아이템을 최종 확정하겠습니다.'
          ] : null),
          attachments,
          blockedImages: []
        }
      ];
      if (idx % 5 === 0) {
        msgs.push({
          id: 'm-' + id + '-2',
          depth: 1,
          from: { name: '김도현 팀장', email: 'dh.kim@hanbit-tech.co.kr', initials: '김도', dept: '자동화설비팀' },
          to: [`${item.sender.name} <${item.sender.email}>`, `강승우 <${SELF_USER.email}>`],
          cc: [],
          ts: ts + 45 * MIN,
          snippet: '공유 감사합니다. 강승우 수석님 검토 후 이번 주 점검 계획에 반영하겠습니다.',
          html: simpleHtml(['공유 감사합니다. 데이터 수치가 안정적이네요. 강승우 수석님 검토 후 이번 주 점검 계획에 반영하겠습니다.']),
          quoted: `${item.sender.name}: ${item.snip}`,
          attachments: [],
          blockedImages: []
        });
      }
      threads.push({
        id,
        folderId: 'f-inbox',
        labels: item.label ? [item.label] : [],
        subject: item.subj,
        starred: item.star,
        unread: item.unread,
        replied: idx % 4 === 1,
        sizeKb: item.kb,
        messages: msgs
      });
    });

    return threads;
  }

  // Background proactive AI draft presets for simulation button
  const BG_AI_SCENARIOS = [
    {
      replyThreadId: 't-1002',
      to: 'yj.choi@hanbit-tech.co.kr',
      cc: 'dh.kim@hanbit-tech.co.kr, jh.lee@hanbit-tech.co.kr',
      subject: 'Re: 3공장 C라인 비전검사 알고리즘 v3.4 필드 검증 결과 및 차광 후드 설치 요청',
      body:
        '최유진 차장님 안녕하세요, 강승우입니다.\n\n' +
        'C라인 비전검사 v3.4 필드 검증 결과 확인했습니다. 미검출률(-81.0%)과 과검출률(-65.4%) 개선 수치가 매우 안정적이네요.\n\n' +
        '1. 북측 출입문 차광 후드 2개소 설치: 12/27(일) 정기점검 목록에 포함하여 설비보전파트와 병행 설치하겠습니다.\n' +
        '2. NAS 30일 로그 보관 증설: IT인프라팀 협의 결과 공유 주시면 1월 A·D라인 확대 일정에 맞춰 반영하겠습니다.\n\n감사합니다.'
    },
    {
      replyThreadId: 't-1003',
      to: 'jm.han@hanbit-tech.co.kr',
      cc: 'dh.kim@hanbit-tech.co.kr, sy.park@hanbit-tech.co.kr',
      subject: 'Re: [필독] 그룹웨어 외부 이미지 차단 강화 및 2027 VPN 인증서 갱신 안내',
      body:
        '한지민 파트장님 안녕하세요, 자동화설비팀 강승우입니다.\n\n' +
        '안내해 주신 외부 이미지 차단 정책 및 2027 VPN 인증서 갱신 일정 확인했습니다.\n' +
        '자동화설비팀 전원 12/29(화) 전까지 신규 인증서 발급 및 OT 점프호스트 2FA 재등록을 완료하도록 팀 내 공지하겠습니다.\n\n감사합니다.'
    },
    {
      replyThreadId: 't-1005',
      to: 'ms.jung@hanbit-tech.co.kr',
      cc: 'jh.lee@hanbit-tech.co.kr, dh.kim@hanbit-tech.co.kr',
      subject: 'Re: 3공장 B라인 단자대 블록(60A) 긴급 발주 입고 예정 안내',
      body:
        '정민수 과장님, 빠른 퀵배송 수배 감사합니다.\n\n' +
        '금일 16:00 전 3공장 정문 도착 확인 즉시 이정훈 선임과 함께 수량·사양 검수 후 ERP 입고 번호(PO-2612-8841) 회신드리겠습니다.\n\n감사합니다.'
    }
  ];

  const state = {
    folders: initialFolders.map(f => ({ ...f })),
    threads: makeSeedThreads(),
    openTabOrder: ['t-3001', 't-3003'],
    bgScenarioIdx: 0,
    seq: 9000
  };

  function nextId(prefix) {
    state.seq += 1;
    return `${prefix}-${state.seq}`;
  }

  function threadLatestTs(t) {
    return t.messages.length ? t.messages[t.messages.length - 1].ts : BASE_NOW;
  }

  function threadHasAttachments(t) {
    return t.messages.some(m => m.attachments && m.attachments.length > 0);
  }

  function threadMatchesFolder(t, folderId) {
    if (folderId === 'f-all') return t.folderId !== 'f-spam' && t.folderId !== 'f-trash';
    if (folderId === 'f-starred') return t.starred && t.folderId !== 'f-trash' && t.folderId !== 'f-spam';
    if (folderId === 'f-attach') return threadHasAttachments(t) && t.folderId !== 'f-trash' && t.folderId !== 'f-spam';
    return t.folderId === folderId || (t.labels && t.labels.includes(folderId) && t.folderId !== 'f-trash' && t.folderId !== 'f-spam');
  }

  function formatSummaryThread(t) {
    const first = t.messages[0];
    const last = t.messages[t.messages.length - 1];
    const folder = state.folders.find(f => f.id === t.folderId);
    const labelNames = (t.labels || [])
      .map(id => state.folders.find(f => f.id === id))
      .filter(Boolean)
      .map(f => ({ id: f.id, name: f.name }));

    return {
      id: t.id,
      folderId: t.folderId,
      folderName: folder ? folder.name : '',
      labels: labelNames,
      subject: t.subject,
      starred: t.starred,
      unread: t.unread,
      replied: t.replied,
      isDraft: !!t.isDraft,
      draftOrigin: t.draftMeta ? t.draftMeta.origin : null,
      draftTabOpen: t.draftMeta ? Boolean(t.draftMeta.tabOpen) : false,
      sizeKb: t.sizeKb,
      messageCount: t.messages.length,
      hasAttachments: threadHasAttachments(t),
      hasBlockedImages: t.messages.some(m => m.blockedImages && m.blockedImages.length > 0),
      readReceipt: t.readReceipt || null,
      latestTs: last.ts,
      senderName: last.from.name,
      senderEmail: last.from.email,
      senderInitials: last.from.initials,
      firstSenderName: first.from.name,
      snippet: last.snippet
    };
  }

  function formatDraftDto(t) {
    const dm = t.draftMeta;
    return {
      id: t.id,
      origin: dm.origin,
      aiLinked: dm.aiLinked,
      tabOpen: dm.tabOpen,
      hasNoticeDot: dm.hasNoticeDot,
      aiGeneratedBanner: dm.aiGeneratedBanner,
      aiExcludedManual: dm.aiExcludedManual,
      replyThreadId: dm.replyThreadId,
      isSelfMail: dm.isSelfMail,
      to: dm.to,
      cc: dm.cc,
      bcc: dm.bcc,
      subject: dm.subject,
      body: dm.body,
      attachments: JSON.parse(JSON.stringify(dm.attachments || [])),
      undoStack: JSON.parse(JSON.stringify(dm.undoStack || [])),
      pendingAiDiff: dm.pendingAiDiff ? JSON.parse(JSON.stringify(dm.pendingAiDiff)) : null,
      updatedAt: dm.updatedAt
    };
  }

  function findDraftThread(draftId) {
    return state.threads.find(t => t.id === draftId && t.isDraft && t.draftMeta) || null;
  }

  function generateContextualReplyBody(t) {
    const last = t.messages[t.messages.length - 1];
    if (t.id === 't-1001') {
      return (
        '김도현 팀장님, 이정훈 선임님 안녕하세요. 강승우입니다.\n\n' +
        '12/26(토)~27(일) 3공장 Q4 정기점검 실행계획 및 예산안(2,840만원) 검토 완료했습니다.\n' +
        'B라인 #2 인버터 단자대(68.4°C) 신품 교체 및 토요일 08:20 TBM 일정 포함하여 최종 승인 회신드립니다.\n\n' +
        '내일 오전 본부장님 결재 상신 및 현장 공지 진행 부탁드립니다.\n감사합니다.'
      );
    }
    if (t.id === 't-1002') {
      return BG_AI_SCENARIOS[0].body;
    }
    if (t.id === 't-1003') {
      return BG_AI_SCENARIOS[1].body;
    }
    if (t.id === 't-1005') {
      return BG_AI_SCENARIOS[2].body;
    }
    return (
      `${last.from.name}님 안녕하세요, 강승우입니다.\n\n` +
      `전달주신 "${t.subject}" 내용 잘 확인했습니다.\n` +
      `공유해 주신 일정 및 세부 항목에 이견 없으며, 예정대로 진행 부탁드립니다.\n\n` +
      `현장 준비 중 추가 협의가 필요한 사항이 생기면 바로 공유 부탁드립니다.\n감사합니다.`
    );
  }

  function buildAiRewriteProposal(dm, instruction) {
    const instr = String(instruction || '').trim();
    const curTo = dm.to || '';
    const curCc = dm.cc || '';
    const curBcc = dm.bcc || '';
    const curSubj = dm.subject || '';
    const curBody = dm.body || '';

    let nextTo = curTo;
    let nextCc = curCc;
    let nextSubj = curSubj;
    let nextBody = curBody;

    if (instr.includes('참조') || instr.includes('팀장') || instr.toLowerCase().includes('cc')) {
      const ccArr = parseAddrList(curCc);
      const toArr = parseAddrList(curTo);
      const candidate = !toArr.includes('dh.kim@hanbit-tech.co.kr') && !ccArr.includes('dh.kim@hanbit-tech.co.kr')
        ? 'dh.kim@hanbit-tech.co.kr'
        : (!ccArr.includes('ts.oh@hanbit-tech.co.kr') ? 'ts.oh@hanbit-tech.co.kr' : 'sy.park@hanbit-tech.co.kr');
      if (!ccArr.includes(candidate)) ccArr.push(candidate);
      nextCc = ccArr.join(', ');
      if (curSubj && !curSubj.includes('[일정 공유]')) {
        nextSubj = curSubj.startsWith('Re:') ? curSubj : `[일정 공유] ${curSubj}`;
      }
      const lines = curBody.trim().split('\n').filter(Boolean);
      const greeting = lines[0] || '안녕하세요, 강승우입니다.';
      const middle = lines.slice(1, -1).join('\n') || '관련 검토 사항 공유드립니다.';
      nextBody =
        `${greeting}\n\n` +
        `${middle}\n\n` +
        `[주요 일정 요약]\n` +
        `- 사전 검토 및 의견 취합: 12/23(수) 17:00까지\n` +
        `- 최종 확정 및 현장 공유: 12/24(목) 오전\n\n` +
        `김도현 팀장님(참조)께서도 함께 검토하실 수 있도록 참조에 추가했습니다. 의견 부탁드립니다.\n감사합니다.`;
    } else if (instr.includes('간결') || instr.includes('정중')) {
      const lines = curBody.trim().split('\n').filter(l => l.trim());
      const core = lines.slice(1).join(' ').replace(/\s+/g, ' ').slice(0, 140);
      nextBody =
        `안녕하세요, 생산기술본부 강승우입니다.\n\n` +
        `바쁘신 중 검토 감사드립니다. 전달드린 핵심 내용을 간결하게 정리해 공유드립니다.\n` +
        `- 핵심 사항: ${core || '요청드린 일정 및 검토 항목 확인 요청'}\n` +
        `- 회신 요청: 검토 후 이견 또는 보완 사항 회신 부탁드립니다.\n\n` +
        `확인 감사드립니다.`;
    } else if (instr.includes('불릿') || instr.includes('액션')) {
      const paras = curBody.trim().split(/\n+/).map(s => s.trim()).filter(Boolean);
      const first = paras[0] || '안녕하세요, 강승우입니다.';
      const items = paras.slice(1).filter(p => !p.includes('감사합니다'));
      const bullets = (items.length ? items : ['세부 일정 및 담당 파트 확정', '현장 안전점검 기준 확인']).map(x => `• ${x.replace(/^[-•\d.]+\s*/, '')}`);
      nextBody =
        `${first}\n\n` +
        `핵심 액션 아이템을 항목별로 정리드립니다.\n` +
        bullets.join('\n') +
        `\n\n일정 및 담당 항목 확인 후 회신 부탁드립니다. 감사합니다.`;
    } else {
      const note = instr || '문장 다듬기';
      nextBody =
        `${curBody.trim()}\n\n` +
        `[보완 반영 — ${note}]\n` +
        `관련 일정 및 세부 검토 기준에 추가 확인이 필요하시면 편하게 회신 부탁드립니다.`;
    }

    const toDiff = computeAddrDiff(curTo, nextTo);
    const ccDiff = computeAddrDiff(curCc, nextCc);
    const hasRecipientChanges = toDiff.added.length > 0 || toDiff.removed.length > 0 || ccDiff.added.length > 0 || ccDiff.removed.length > 0;

    return {
      instruction: instr || 'AI 문장 다듬기',
      proposedTo: nextTo,
      proposedCc: nextCc,
      proposedBcc: curBcc,
      proposedSubject: nextSubj,
      proposedBody: nextBody,
      subjectChanged: nextSubj !== curSubj,
      hasRecipientChanges,
      recipientChanges: {
        addedTo: toDiff.added,
        removedTo: toDiff.removed,
        addedCc: ccDiff.added,
        removedCc: ccDiff.removed
      }
    };
  }

  // ---- Public Decoupled Adapter API ----
  const api = {
    selfUser: SELF_USER,

    async getAdapterInfo() {
      return JSON.parse(JSON.stringify(ADAPTER_INFO));
    },

    async listFolders() {
      return state.folders.map(f => {
        const matched = state.threads.filter(t => threadMatchesFolder(t, f.id));
        const unread = matched.filter(t => t.unread).length;
        return {
          ...f,
          totalCount: matched.length,
          unreadCount: f.id === 'f-drafts' ? matched.length : unread
        };
      });
    },

    async createFolder({ name }) {
      const clean = String(name || '').trim();
      if (!clean) throw new Error('메일함 이름을 입력해 주세요.');
      const folder = {
        id: nextId('f-custom'),
        name: clean,
        group: 'custom',
        role: 'custom',
        icon: 'folder',
        ai_read_allowed: true,
        ai_configurable: true
      };
      const sysIdx = state.folders.findIndex(f => f.group === 'system');
      if (sysIdx >= 0) state.folders.splice(sysIdx, 0, folder);
      else state.folders.push(folder);
      return { ...folder, totalCount: 0, unreadCount: 0 };
    },

    async toggleFolderAiAccess(folderId, allowed) {
      const f = state.folders.find(x => x.id === folderId);
      if (!f) throw new Error('폴더를 찾을 수 없습니다.');
      if (!f.ai_configurable) return { ...f };
      f.ai_read_allowed = Boolean(allowed);
      return { ...f };
    },

    async listThreads(opts = {}) {
      const {
        folderId = 'f-inbox',
        filterUnread = false,
        query = '',
        advanced = {},
        sortBy = 'date',
        sortDir = 'desc',
        offset = 0,
        limit = 15
      } = opts;

      let list = state.threads.filter(t => threadMatchesFolder(t, folderId));
      if (filterUnread || advanced.unreadOnly) list = list.filter(t => t.unread);
      if (advanced.hasAttachment) list = list.filter(t => threadHasAttachments(t));
      if (advanced.starredOnly) list = list.filter(t => t.starred);
      if (advanced.aiAllowedOnly) {
        const allowedSet = new Set(state.folders.filter(f => f.ai_read_allowed).map(f => f.id));
        list = list.filter(t => allowedSet.has(t.folderId));
      }
      if (advanced.sender && advanced.sender.trim()) {
        const s = advanced.sender.trim().toLowerCase();
        list = list.filter(t => t.messages.some(m =>
          m.from.name.toLowerCase().includes(s) || m.from.email.toLowerCase().includes(s)
        ));
      }
      if (advanced.subject && advanced.subject.trim()) {
        const sub = advanced.subject.trim().toLowerCase();
        list = list.filter(t => t.subject.toLowerCase().includes(sub));
      }
      if (query && query.trim()) {
        const q = query.trim().toLowerCase();
        list = list.filter(t =>
          t.subject.toLowerCase().includes(q) ||
          t.messages.some(m =>
            m.from.name.toLowerCase().includes(q) ||
            m.from.email.toLowerCase().includes(q) ||
            m.snippet.toLowerCase().includes(q) ||
            (m.attachments || []).some(a => a.name.toLowerCase().includes(q))
          )
        );
      }

      const dir = sortDir === 'asc' ? 1 : -1;
      list = [...list].sort((a, b) => {
        if (sortBy === 'sender') {
          const sa = a.messages[a.messages.length - 1].from.name;
          const sb = b.messages[b.messages.length - 1].from.name;
          return sa.localeCompare(sb, 'ko') * dir;
        }
        if (sortBy === 'subject') return a.subject.localeCompare(b.subject, 'ko') * dir;
        if (sortBy === 'size') return (a.sizeKb - b.sizeKb) * dir;
        return (threadLatestTs(a) - threadLatestTs(b)) * dir;
      });

      const total = list.length;
      const unreadCount = list.filter(t => t.unread).length;
      const slice = list.slice(offset, offset + limit).map(formatSummaryThread);
      return {
        threads: slice,
        total,
        unreadCount,
        offset,
        nextOffset: offset + slice.length,
        hasMore: offset + slice.length < total
      };
    },

    async getThread(threadId) {
      const t = state.threads.find(x => x.id === threadId);
      if (!t) return null;
      const folder = state.folders.find(f => f.id === t.folderId);
      return {
        ...JSON.parse(JSON.stringify(t)),
        folderName: folder ? folder.name : '',
        folderAiAllowed: folder ? Boolean(folder.ai_read_allowed) : false,
        labels: (t.labels || []).map(id => {
          const f = state.folders.find(x => x.id === id);
          return f ? { id: f.id, name: f.name } : null;
        }).filter(Boolean)
      };
    },

    async markRead(threadIds, isRead) {
      const set = new Set(threadIds);
      let changed = 0;
      for (const t of state.threads) {
        if (set.has(t.id) && t.unread === Boolean(isRead)) {
          t.unread = !isRead;
          changed += 1;
        }
      }
      return { changed };
    },

    async markAllRead(folderId) {
      let changed = 0;
      for (const t of state.threads) {
        if (threadMatchesFolder(t, folderId) && t.unread) {
          t.unread = false;
          changed += 1;
        }
      }
      return { changed };
    },

    async toggleStar(threadId) {
      const t = state.threads.find(x => x.id === threadId);
      if (!t) return null;
      t.starred = !t.starred;
      return { id: t.id, starred: t.starred };
    },

    async setStar(threadIds, starred) {
      const set = new Set(threadIds);
      for (const t of state.threads) {
        if (set.has(t.id)) t.starred = Boolean(starred);
      }
      return { ok: true };
    },

    async moveThreads(threadIds, targetFolderId) {
      const set = new Set(threadIds);
      const target = state.folders.find(f => f.id === targetFolderId);
      if (!target) throw new Error('대상 메일함을 찾을 수 없습니다.');
      let moved = 0;
      for (const t of state.threads) {
        if (!set.has(t.id)) continue;
        if (target.group === 'custom') {
          if (!t.labels) t.labels = [];
          if (!t.labels.includes(targetFolderId)) t.labels.push(targetFolderId);
          if (t.folderId === 'f-trash' || t.folderId === 'f-spam') t.folderId = 'f-inbox';
        } else {
          t.folderId = targetFolderId;
        }
        moved += 1;
      }
      return { moved, targetName: target.name };
    },

    async deleteThreads(threadIds, activeFolderId) {
      const set = new Set(threadIds);
      let removed = 0;
      if (activeFolderId === 'f-trash' || activeFolderId === 'f-drafts') {
        const before = state.threads.length;
        state.threads = state.threads.filter(t => !set.has(t.id));
        state.openTabOrder = state.openTabOrder.filter(id => !set.has(id));
        removed = before - state.threads.length;
        return { removed, permanent: true };
      }
      for (const t of state.threads) {
        if (set.has(t.id)) {
          t.folderId = 'f-trash';
          t.unread = false;
          removed += 1;
        }
      }
      return { removed, permanent: false };
    },

    async markSpam(threadIds) {
      const set = new Set(threadIds);
      let count = 0;
      for (const t of state.threads) {
        if (set.has(t.id)) {
          t.folderId = 'f-spam';
          t.unread = false;
          count += 1;
        }
      }
      return { count };
    },

    async emptyFolder(folderId) {
      if (folderId !== 'f-spam' && folderId !== 'f-trash') {
        throw new Error('스팸메일함 또는 휴지통만 비울 수 있습니다.');
      }
      const before = state.threads.length;
      state.threads = state.threads.filter(t => t.folderId !== folderId);
      return { removed: before - state.threads.length };
    },

    // ---- Unified Multi-Draft Tab APIs ----
    async listOpenDraftTabs() {
      const valid = [];
      for (const id of state.openTabOrder) {
        const t = findDraftThread(id);
        if (t && t.draftMeta.tabOpen) valid.push(formatDraftDto(t));
      }
      return valid;
    },

    async getDraft(draftId) {
      const t = findDraftThread(draftId);
      return t ? formatDraftDto(t) : null;
    },

    async openDraftTab(draftId) {
      const t = findDraftThread(draftId);
      if (!t) throw new Error('임시저장 초안을 찾을 수 없습니다.');
      t.draftMeta.tabOpen = true;
      if (!state.openTabOrder.includes(t.id)) {
        state.openTabOrder.push(t.id);
      }
      return formatDraftDto(t);
    },

    async createDraftTab(opts = {}) {
      const id = nextId('t-draft');
      const origin = opts.origin === 'ai' ? 'ai' : 'human';
      const aiLinked = typeof opts.aiLinked === 'boolean' ? opts.aiLinked : origin === 'ai';
      const created = makeDraftThread({
        id,
        origin,
        aiLinked,
        tabOpen: true,
        hasNoticeDot: Boolean(opts.background || opts.hasNoticeDot),
        aiGeneratedBanner: Boolean(opts.aiGeneratedBanner),
        aiExcludedManual: Boolean(opts.aiExcludedManual),
        replyThreadId: opts.replyThreadId || null,
        isSelfMail: Boolean(opts.isSelfMail),
        to: opts.to || '',
        cc: opts.cc || '',
        bcc: opts.bcc || '',
        subject: opts.subject || '',
        body: opts.body || '',
        attachments: opts.attachments || [],
        undoStack: opts.undoStack || [],
        ts: Date.now()
      });
      state.threads.unshift(created);
      state.openTabOrder.push(id);
      return formatDraftDto(created);
    },

    async updateDraft(draftId, patch = {}) {
      const t = findDraftThread(draftId);
      if (!t) throw new Error('초안을 찾을 수 없습니다.');
      const dm = t.draftMeta;
      for (const k of ['to', 'cc', 'bcc', 'subject', 'body', 'attachments', 'hasNoticeDot', 'aiGeneratedBanner']) {
        if (Object.prototype.hasOwnProperty.call(patch, k)) {
          dm[k] = k === 'attachments' ? JSON.parse(JSON.stringify(patch[k])) : patch[k];
        }
      }
      dm.updatedAt = Date.now();
      syncDraftThreadMessage(t);
      return formatDraftDto(t);
    },

    // Closing a tab via `×` keeps the draft safely in 임시보관함!
    async closeDraftTab(draftId) {
      const t = findDraftThread(draftId);
      if (!t) return { ok: false };
      t.draftMeta.tabOpen = false;
      t.draftMeta.hasNoticeDot = false;
      state.openTabOrder = state.openTabOrder.filter(id => id !== draftId);
      return { ok: true, retainedInDrafts: true };
    },

    // Permanent deletion via `초안 삭제` removes from 임시보관함 & tab strip
    async deleteDraftPermanently(draftId) {
      const before = state.threads.length;
      state.threads = state.threads.filter(t => t.id !== draftId);
      state.openTabOrder = state.openTabOrder.filter(id => id !== draftId);
      return { deleted: state.threads.length < before };
    },

    async setDraftAiLinked(draftId, linked) {
      const t = findDraftThread(draftId);
      if (!t) throw new Error('초안을 찾을 수 없습니다.');
      t.draftMeta.aiLinked = Boolean(linked);
      if (!linked) {
        t.draftMeta.pendingAiDiff = null;
      }
      return formatDraftDto(t);
    },

    async createAiDraftForThread(threadId, opts = {}) {
      const t = state.threads.find(x => x.id === threadId);
      if (!t) throw new Error('대상 스레드를 찾을 수 없습니다.');
      const folder = state.folders.find(f => f.id === t.folderId);
      const aiExcludedManual = folder ? !folder.ai_read_allowed : false;
      const last = t.messages[t.messages.length - 1];
      const replyTo = last.from.email === SELF_USER.email
        ? (last.to[0] ? last.to[0].replace(/.*<([^>]+)>.*/, '$1') : 'dh.kim@hanbit-tech.co.kr')
        : last.from.email;
      const ccList = (last.cc || [])
        .map(x => { const m = x.match(/<([^>]+)>/); return m ? m[1] : x.trim(); })
        .filter(e => e && e !== SELF_USER.email && e !== replyTo);
      const subj = t.subject.startsWith('Re:') ? t.subject : `Re: ${t.subject}`;
      const body = generateContextualReplyBody(t);

      return this.createDraftTab({
        origin: 'ai',
        aiLinked: true,
        background: Boolean(opts.background),
        aiGeneratedBanner: true,
        aiExcludedManual,
        replyThreadId: t.id,
        to: replyTo,
        cc: ccList.join(', '),
        subject: subj,
        body,
        undoStack: [
          {
            to: replyTo,
            cc: ccList.join(', '),
            bcc: '',
            subject: subj,
            body: '',
            label: 'AI 초안 생성 전(빈 본문)'
          }
        ]
      });
    },

    async simulateBackgroundAiDraft() {
      const scenario = BG_AI_SCENARIOS[state.bgScenarioIdx % BG_AI_SCENARIOS.length];
      state.bgScenarioIdx += 1;
      return this.createDraftTab({
        origin: 'ai',
        aiLinked: true,
        background: true,
        hasNoticeDot: true,
        aiGeneratedBanner: true,
        replyThreadId: scenario.replyThreadId,
        to: scenario.to,
        cc: scenario.cc,
        subject: scenario.subject,
        body: scenario.body,
        undoStack: [
          {
            to: scenario.to,
            cc: scenario.cc,
            bcc: '',
            subject: scenario.subject,
            body: '',
            label: 'AI 백그라운드 초안 생성 전'
          }
        ]
      });
    },

    async requestAiRewrite(draftId, instruction) {
      const t = findDraftThread(draftId);
      if (!t) throw new Error('초안을 찾을 수 없습니다.');
      const dm = t.draftMeta;
      if (!dm.aiLinked) {
        throw new Error('비공개 작성 모드입니다. 먼저 "현재 세션과 공동 작성"을 켜 주세요.');
      }

      // If empty draft -> fill immediately with 1-click undo!
      if (!String(dm.body || '').trim()) {
        dm.undoStack.push({
          to: dm.to,
          cc: dm.cc,
          bcc: dm.bcc,
          subject: dm.subject,
          body: dm.body,
          label: 'AI 초안 작성 전(빈 본문)'
        });
        const parentThread = dm.replyThreadId ? state.threads.find(x => x.id === dm.replyThreadId) : null;
        dm.body = parentThread
          ? generateContextualReplyBody(parentThread)
          : `안녕하세요, 생산기술본부 강승우입니다.\n\n요청하신 "${instruction || dm.subject || '업무 협의'}" 건과 관련하여 주요 검토 내용을 정리해 공유드립니다.\n\n1. 현황 요약 및 검토 포인트\n2. 예정 일정 및 담당 파트 확인\n\n검토 후 의견 회신 부탁드립니다.\n감사합니다.`;
        if (!dm.subject.trim() && instruction) {
          dm.subject = `[검토 요청] ${instruction.slice(0, 28)}`;
        }
        dm.aiGeneratedBanner = true;
        dm.pendingAiDiff = null;
        dm.updatedAt = Date.now();
        syncDraftThreadMessage(t);
        return { mode: 'filled', draft: formatDraftDto(t) };
      }

      // Already has human-edited text -> NEVER overwrite! Produce inline diff preview!
      dm.pendingAiDiff = buildAiRewriteProposal(dm, instruction);
      dm.hasNoticeDot = true;
      dm.updatedAt = Date.now();
      return { mode: 'diff', draft: formatDraftDto(t) };
    },

    async applyPendingAiDiff(draftId) {
      const t = findDraftThread(draftId);
      if (!t || !t.draftMeta.pendingAiDiff) throw new Error('반영할 AI 수정 제안이 없습니다.');
      const dm = t.draftMeta;
      const diff = dm.pendingAiDiff;
      dm.undoStack.push({
        to: dm.to,
        cc: dm.cc,
        bcc: dm.bcc,
        subject: dm.subject,
        body: dm.body,
        label: `AI 수정 적용 전 (${diff.instruction})`
      });
      dm.to = diff.proposedTo;
      dm.cc = diff.proposedCc;
      dm.bcc = diff.proposedBcc;
      dm.subject = diff.proposedSubject;
      dm.body = diff.proposedBody;
      dm.pendingAiDiff = null;
      dm.hasNoticeDot = false;
      dm.aiGeneratedBanner = false;
      dm.updatedAt = Date.now();
      syncDraftThreadMessage(t);
      return formatDraftDto(t);
    },

    async discardPendingAiDiff(draftId) {
      const t = findDraftThread(draftId);
      if (!t) throw new Error('초안을 찾을 수 없습니다.');
      t.draftMeta.pendingAiDiff = null;
      t.draftMeta.hasNoticeDot = false;
      return formatDraftDto(t);
    },

    async undoDraftAiEdit(draftId) {
      const t = findDraftThread(draftId);
      if (!t) throw new Error('초안을 찾을 수 없습니다.');
      const dm = t.draftMeta;
      const prev = dm.undoStack.pop();
      if (!prev) throw new Error('되돌릴 이전 내용이 없습니다.');
      dm.to = prev.to;
      dm.cc = prev.cc;
      dm.bcc = prev.bcc;
      dm.subject = prev.subject;
      dm.body = prev.body;
      dm.aiGeneratedBanner = false;
      dm.pendingAiDiff = null;
      dm.updatedAt = Date.now();
      syncDraftThreadMessage(t);
      return { draft: formatDraftDto(t), restoredLabel: prev.label };
    },

    async sendDraft(draftId) {
      const t = findDraftThread(draftId);
      if (!t) throw new Error('발송할 초안을 찾을 수 없습니다.');
      const dm = t.draftMeta;
      const toList = parseAddrList(dm.to);
      if (!toList.length) throw new Error('받는사람을 한 명 이상 입력해 주세요.');
      const subj = String(dm.subject || '').trim() || '(제목 없음)';
      const body = String(dm.body || '');
      const now = Date.now();
      const snippet = body.trim().replace(/\s+/g, ' ').slice(0, 110) || '(본문 없음)';
      const ccList = parseAddrList(dm.cc);

      const newMsg = {
        id: nextId('m-sent'),
        depth: 0,
        from: { name: SELF_USER.name, email: SELF_USER.email, initials: SELF_USER.initials, dept: SELF_USER.dept },
        to: toList,
        cc: ccList,
        bcc: parseAddrList(dm.bcc),
        ts: now,
        snippet,
        html: plainTextToHtml(body),
        attachments: JSON.parse(JSON.stringify(dm.attachments || [])),
        blockedImages: []
      };

      let updatedThreadId = null;
      if (dm.replyThreadId) {
        const parent = state.threads.find(x => x.id === dm.replyThreadId);
        if (parent) {
          const lastDepth = parent.messages.length ? parent.messages[parent.messages.length - 1].depth : 0;
          newMsg.depth = Math.min(2, lastDepth + 1);
          parent.messages.push(newMsg);
          parent.replied = true;
          parent.unread = false;
          parent.sizeKb += Math.max(8, Math.round(body.length / 30));
          updatedThreadId = parent.id;
        }
      }

      const targetFolder = dm.isSelfMail ? 'f-self' : 'f-sent';
      const sentEntry = {
        id: nextId('t-sent'),
        folderId: targetFolder,
        labels: [],
        subject: subj,
        starred: false,
        unread: false,
        replied: false,
        sizeKb: Math.max(14, Math.round(body.length / 30) + (dm.attachments || []).reduce((s, a) => s + a.sizeKb, 0)),
        readReceipt: dm.isSelfMail ? null : { read: 0, total: toList.length, details: `${toList[0]} 외 ${Math.max(0, toList.length - 1)}명 (수신 대기)` },
        messages: [{ ...newMsg, id: nextId('m-copy'), depth: 0 }]
      };
      state.threads.unshift(sentEntry);

      // Remove sent draft from 임시보관함 and tab strip
      state.threads = state.threads.filter(x => x.id !== draftId);
      state.openTabOrder = state.openTabOrder.filter(id => id !== draftId);

      return {
        sentThreadId: sentEntry.id,
        updatedThreadId,
        isSelfMail: dm.isSelfMail,
        message: newMsg
      };
    },

    // Quick-reply direct send (from bottom of Thread Reader)
    async sendQuickReply({ replyThreadId, to, subject, body }) {
      const draft = await this.createDraftTab({
        origin: 'human',
        aiLinked: false,
        replyThreadId,
        to,
        subject,
        body
      });
      return this.sendDraft(draft.id);
    },

    async listDirectory(query = '') {
      const q = String(query || '').trim().toLowerCase();
      if (!q) return JSON.parse(JSON.stringify(DIRECTORY));
      return DIRECTORY.filter(c =>
        c.name.toLowerCase().includes(q) ||
        c.dept.toLowerCase().includes(q) ||
        c.title.toLowerCase().includes(q) ||
        c.email.toLowerCase().includes(q)
      );
    }
  };

  global.WsMailMockApi = api;
})(window);
