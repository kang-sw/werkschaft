/**
 * mock-api.js — Decoupled fixture & contract adapter for the Werkschaft
 * <ws:view> Editorial & Readability Mockup (interactive-mock mode).
 *
 * All payloads are kept in-memory synchronously so the opaque-origin
 * whiteboard sandbox never performs lazy network fetches past the 15-min TTL.
 * Shapes mirror a portable production article/view API envelope:
 *   { ok: true, data: ..., meta: { version, generatedAt } }
 */
(function (global) {
  'use strict';

  const API_META = {
    contract: 'ws-view-article/v0-draft',
    compatTier: 'T1 (body-child fallback)',
    articleId: 'orbital-probability-cloud'
  };

  /** @type {Array<{id:string, short:string, badge:string, title:string, tagline:string, proposedTags:string[]}>} */
  const PROTOTYPES = [
    {
      id: 'before',
      short: '현행 Before',
      badge: '현재 .md',
      title: '현행 Before — 현재 Werkschaft .md 렌더링',
      tagline: 'h1~h6 크기 동일(inherit), 6px 좁은 여백, keep-all 미적용, 직관과 수식이 한 줄글에 뒤섞인 현행 기준선',
      proposedTags: ['(기존 Markdown만 사용)']
    },
    {
      id: 'a',
      short: '시안 A',
      badge: '사이드노트',
      title: '시안 A — Tufte 사이드노트 + 좁은 창 자동 팝오버',
      tagline: '본문은 매끄러운 일상어 한 트랙으로 읽고, 넓은 화면은 같은 줄 우측 여백에·좁은 화면은 제자리 인라인 펼침으로 수식을 제공',
      proposedTags: ['<v:article>', '<v:note>', '<v:figure>']
    },
    {
      id: 'b',
      short: '시안 B',
      badge: '지식 칩',
      title: '시안 B — 인라인 지식 칩 + 제자리 팝오버/마이크로 카드',
      tagline: '본문 속 점선 칩을 누르면 문맥을 벗어나지 않고 수식·직관·미니 도식이 제자리에서 열리는 온디맨드 렌즈',
      proposedTags: ['<v:article>', '<v:term>', '<v:figure>']
    },
    {
      id: 'c',
      short: '시안 C',
      badge: '심화 레일',
      title: '시안 C — 들여쓰기 심화 레일 + 전역 깊이 슬라이더',
      tagline: '각 직관 문단 아래 조용한 1줄 레일로 심화 설명을 접어 두고, 상단 깊이 슬라이더로 전체 밀도를 즉시 조절',
      proposedTags: ['<v:article>', '<v:deep>', '<v:figure>']
    },
    {
      id: 'd',
      short: '시안 D',
      badge: '2단 스플릿',
      title: '시안 D — 2단 "직관 ↔ 엄밀" 동기화 스플릿 (Distill/Stripe형)',
      tagline: '왼쪽은 일상어 이야기, 오른쪽은 대응 수식·양자수 카드를 행 단위로 정렬·동기화(좁은 창은 [직관|수식] 칩 전환)',
      proposedTags: ['<v:split>', '<v:beat>', '<v:kv>', '<v:figure>']
    },
    {
      id: 'e',
      short: '시안 E',
      badge: '풀조합 DSL',
      title: '시안 E — 아티클 프리미티브 풀조합 + 백링크 각주',
      tagline: '결론 우선 리드·핵심 수치 스트립·오해 vs 실재 비교·단계별 워크스루·인터랙티브 도식·백링크 각주의 완성형 조합',
      proposedTags: ['<v:lead>', '<v:metric>', '<v:compare>', '<v:steps>', '<v:figure>', '<v:footnotes>']
    }
  ];

  /** Deep technical layers (the exact 5 items tested across every prototype) */
  const TECH_ITEMS = [
    {
      id: 'larmor',
      num: 1,
      tone: 'amber',
      chipText: '라모어 복사 붕괴',
      chipTag: '~10⁻¹¹ s',
      railTitle: '고전 전자기학의 붕괴 역설 — 라모어 복사 공식',
      shortTitle: '라모어 복사와 10⁻¹¹초 붕괴',
      equationHtml:
        '<span class="m-var">P</span> <span class="m-op">=</span> ' +
        '<span class="m-frac"><span class="m-num"><span class="m-var">q</span><sup>2</sup><span class="m-var">a</span><sup>2</sup></span>' +
        '<span class="m-den">6<span class="m-sym">π</span><span class="m-sym">ε</span><sub>0</sub><span class="m-var">c</span><sup>3</sup></span></span>' +
        '<span class="m-sep">,&nbsp;&nbsp;</span>' +
        '<span class="m-sym">τ</span><sub>collapse</sub> <span class="m-op">≈</span> 1.6 <span class="m-op">×</span> 10<sup>−11</sup> <span class="m-unit">s</span>',
      intuition:
        '원운동은 속력이 일정해도 방향이 매 순간 바뀌는 가속 운동입니다. 맥스웰 방정식에 따르면 가속되는 전하는 전자기파를 방출해 에너지를 잃고, 수소 원자의 전자는 약 100억 분의 1초 만에 나선형으로 핵에 추락해야 합니다.',
      rigor:
        '라모어(Larmor) 공식에 의해 복사 출력은 가속도의 제곱(a²)에 비례합니다. 반지름 r ≈ 0.53 Å 궤도에서 구심가속도는 ~9×10²² m/s²에 달해, 연속 궤도 모델은 안정된 원자의 존재 자체를 설명할 수 없습니다.',
      kv: [
        { k: '붕괴 시간 τ', v: '~1.6 × 10⁻¹¹ s', tone: 'amber', mono: true },
        { k: '구심 가속도 a', v: '~9.0 × 10²² m/s²', mono: true },
        { k: '핵심 모순', v: '안정된 물질 자체가 불가능', tone: 'amber' }
      ],
      miniSvg: 'spiral'
    },
    {
      id: 'schrodinger',
      num: 2,
      tone: 'blue',
      chipText: '정상파 경계 조건',
      chipTag: 'Ĥψ = Eψ',
      railTitle: '시간 독립 슈뢰딩거 방정식과 에너지 양자화',
      shortTitle: '슈뢰딩거 정상파와 양자화',
      equationHtml:
        '<span class="m-op">[</span> <span class="m-op">−</span>' +
        '<span class="m-frac"><span class="m-num"><span class="m-sym">ℏ</span><sup>2</sup></span><span class="m-den">2<span class="m-var">m</span></span></span>' +
        '<span class="m-sym">∇</span><sup>2</sup> <span class="m-op">−</span> ' +
        '<span class="m-frac"><span class="m-num"><span class="m-var">e</span><sup>2</sup></span><span class="m-den">4<span class="m-sym">π</span><span class="m-sym">ε</span><sub>0</sub><span class="m-var">r</span></span></span>' +
        '<span class="m-op">]</span> <span class="m-sym">ψ</span> <span class="m-op">=</span> <span class="m-var">E</span><span class="m-sym">ψ</span>' +
        '<span class="m-sep">,&nbsp;&nbsp;</span>' +
        '<span class="m-var">E</span><sub><span class="m-var">n</span></sub> <span class="m-op">=</span> <span class="m-op">−</span><span class="m-frac"><span class="m-num">13.6 eV</span><span class="m-den"><span class="m-var">n</span><sup>2</sup></span></span>',
      intuition:
        '핵 주변을 감싸는 전자파가 제자리에서 소멸하지 않으려면, 한 바퀴 돌았을 때 파동의 마루와 마루가 정확히 맞물리는 정수 배 정상파만 살아남습니다. 양자화는 신비한 규칙이 아니라 파동의 경계 조건이 낳은 필연적 결과입니다.',
      rigor:
        '쿨롱 퍼텐셜 V(r) = −e²/(4πε₀r) 하에서 시간 독립 슈뢰딩거 방정식의 유한하고 단일값인 해(정상 상태)를 구하면, 이산적인 고유 에너지 Eₙ = −13.6/n² eV만 허용됩니다. 이 상태에서는 확률 밀도가 시간에 무관하므로 복사가 일어나지 않습니다.',
      kv: [
        { k: '바닥 상태 E₁', v: '−13.6 eV (n = 1)', tone: 'blue', mono: true },
        { k: '보어 반지름 a₀', v: '0.529 Å (52.9 pm)', mono: true },
        { k: '안정성 이유', v: '정상 상태는 |ψ|²가 시간 불변', tone: 'green' }
      ],
      miniSvg: 'standing'
    },
    {
      id: 'born',
      num: 3,
      tone: 'purple',
      chipText: '확률 밀도 |ψ|²',
      chipTag: 'Born 규칙',
      railTitle: '파동함수 ψ(r, θ, φ)와 보른(Born) 확률 해석',
      shortTitle: '파동함수와 보른 확률 밀도',
      equationHtml:
        '<span class="m-var">P</span>(<span class="m-var">r</span>,<span class="m-sym">θ</span>,<span class="m-sym">φ</span>)<span class="m-var">dV</span> <span class="m-op">=</span> ' +
        '|<span class="m-sym">ψ</span>(<span class="m-var">r</span>,<span class="m-sym">θ</span>,<span class="m-sym">φ</span>)|<sup>2</sup><span class="m-var">dV</span>' +
        '<span class="m-sep">,&nbsp;&nbsp;</span>' +
        '<span class="m-sym">∫</span><sub>all</sub> |<span class="m-sym">ψ</span>|<sup>2</sup><span class="m-var">dV</span> <span class="m-op">=</span> 1',
      intuition:
        '파동함수 ψ 자체는 양수(+)와 음수(−) 부호(위상)를 가진 진폭이어서 직접 관측되지 않습니다. 대신 그 절댓값을 제곱한 |ψ|²가 특정 지점에서 전자를 발견할 확률의 짙고 옅음을 결정합니다.',
      rigor:
        '구면좌표에서 ψₙₗₘ(r,θ,φ) = Rₙₗ(r)·Yₗᵐ(θ,φ)로 변수 분리됩니다. 흔히 보는 오비탈 그림은 |ψ|²을 적분했을 때 전자를 발견할 확률이 90%가 되는 등밀도 경계면(또는 점밀도 구름)을 시각화한 것입니다.',
      kv: [
        { k: '변수 분리', v: 'ψ = Rₙₗ(r) · Yₗᵐ(θ, φ)', tone: 'purple', mono: true },
        { k: '물리량 의미', v: '|ψ|² = 단위 부피당 발견 확률', mono: true },
        { k: '표준 등치면', v: '누적 확률 90% 경계', tone: 'blue' }
      ],
      miniSvg: 'born'
    },
    {
      id: 'nodes',
      num: 4,
      tone: 'green',
      chipText: '양자수·마디면',
      chipTag: 'n, l, mₗ',
      railTitle: '양자수 (n, l, mₗ)와 지름·각 마디면의 기하학',
      shortTitle: '양자수 (n, l, mₗ)와 마디면',
      equationHtml:
        '<span class="m-var">N</span><sub>total</sub> <span class="m-op">=</span> <span class="m-var">n</span> <span class="m-op">−</span> 1' +
        '<span class="m-sep">&nbsp;&nbsp;|&nbsp;&nbsp;</span>' +
        '<span class="m-var">N</span><sub>angular</sub> <span class="m-op">=</span> <span class="m-var">l</span>' +
        '<span class="m-sep">,&nbsp;</span>' +
        '<span class="m-var">N</span><sub>radial</sub> <span class="m-op">=</span> <span class="m-var">n</span> <span class="m-op">−</span> <span class="m-var">l</span> <span class="m-op">−</span> 1',
      intuition:
        '기타 줄을 더 높은 배음으로 튕기면 줄이 전혀 떨리지 않는 정지점(마디)이 하나씩 늘어납니다. 3차원 오비탈에서도 에너지가 높아질수록 전자가 발견될 확률이 정확히 0인 평면·원뿔·구껍질 마디면이 생겨 구형(s) → 아령형(p) → 도넛·클로버형(d)으로 모양이 분화됩니다.',
      rigor:
        '주양자수 n(에너지·크기), 방위양자수 l(모양·각마디 수, 0 ≤ l ≤ n−1), 자기양자수 mₗ(공간 배향, −l ≤ mₗ ≤ l)이 오비탈의 기하학을 완전히 결정합니다. 마디면 양쪽에서는 ψ의 부호(위상)가 반전됩니다.',
      kv: [
        { k: '1s (1, 0, 0)', v: '마디 0 (구형 대칭)', tone: 'blue', mono: true },
        { k: '2p_z (2, 1, 0)', v: '각마디 1 (z = 0 평면)', tone: 'amber', mono: true },
        { k: '3d_z² (3, 2, 0)', v: '각마디 2 (θ = 54.7°, 125.3° 원뿔)', tone: 'purple', mono: true }
      ],
      miniSvg: 'nodes'
    },
    {
      id: 'uncertainty',
      num: 5,
      tone: 'blue',
      chipText: '불확정성 원리',
      chipTag: 'Δx·Δp ≥ ℏ/2',
      railTitle: '하이젠베르크 불확정성 원리 — "궤적"이 정의되지 않는 이유',
      shortTitle: '불확정성 원리와 궤적의 부재',
      equationHtml:
        '<span class="m-sym">Δ</span><span class="m-var">x</span> · <span class="m-sym">Δ</span><span class="m-var">p</span> ' +
        '<span class="m-op">≥</span> <span class="m-frac"><span class="m-num"><span class="m-sym">ℏ</span></span><span class="m-den">2</span></span>' +
        '<span class="m-sep">&nbsp;&nbsp;(</span><span class="m-sym">ℏ</span> <span class="m-op">=</span> ' +
        '<span class="m-frac"><span class="m-num"><span class="m-var">h</span></span><span class="m-den">2<span class="m-sym">π</span></span></span><span class="m-sep">)</span>',
      intuition:
        '전자의 길을 못 그리는 건 현미경 성능이 부족해서가 아닙니다. 위치를 원자 크기(Δx ~ 10⁻¹⁰ m) 안으로 좁히면 운동량 폭(Δp)이 자연스럽게 커져, "지금 어디서 어느 속도로 날아가는가"라는 고전적 궤적 개념 자체가 성립하지 않습니다.',
      rigor:
        '위치 연산자 x̂와 운동량 연산자 p̂가 교환하지 않기 때문에([x̂, p̂] = iℏ), 어떤 양자 상태도 날카로운 위치와 날카로운 운동량을 동시에 가질 수 없습니다. 구름은 무지의 표현이 아니라 전자의 실제 존재 방식입니다.',
      kv: [
        { k: '교환자 관계', v: '[x̂, p̂] = iℏ ≠ 0', tone: 'purple', mono: true },
        { k: '최소 한계', v: 'Δx · Δp ≥ 5.27 × 10⁻³⁵ J·s', mono: true },
        { k: '철학적 결론', v: '측정 한계가 아닌 궤적의 비존재', tone: 'green' }
      ],
      miniSvg: 'uncertainty'
    }
  ];

  /** Core article narrative beats (identical substance across all 6 views) */
  const ARTICLE = {
    eyebrow: 'QUANTUM MECHANICS · EDITORIAL READABILITY LAB',
    title: '전자의 오비탈 운동 — 행성 궤도가 아니라 \'확률의 구름\'인 이유',
    subtitle:
      '교과서 표지 속 태양계 모형을 내려놓고, 정상파와 마디면이 빚어내는 진짜 원자의 모습을 일상어와 엄밀한 수식으로 함께 읽습니다.',
    leadConclusion:
      '전자는 원자핵 주위를 행성처럼 빙글빙글 도는 작은 구슬이 아닙니다. 핵 주위를 감싸는 정상파(standing wave)로 존재하기 때문에, 우리가 그릴 수 있는 것은 궤적(선)이 아니라 전자가 발견될 가능성이 짙고 옅게 퍼진 3차원 \'확률의 구름(오비탈)\'뿐입니다.',
    beats: [
      {
        id: 'beat-1',
        techId: 'larmor',
        heading: '1. 행성처럼 돈다면 원자는 눈 깜짝할 새 무너진다',
        intuition:
          '우리가 처음 배우는 원자 그림은 태양계와 닮아 있습니다. 가운데 원자핵이 있고, 전자가 매끈한 타원 레일을 따라 쉼 없이 공전하는 모습이죠. 하지만 이 익숙한 그림에는 치명적인 역설이 숨어 있습니다. 전기를 띤 입자가 방향을 꺾어 원운동을 하면 빛(전자기파)을 내뿜으며 에너지를 잃게 되고, 그 결과 전자는 나선형으로 안쪽으로 말려 들어가 순식간에 원자핵과 충돌해 버립니다. 고전 물리학대로라면 우리 몸과 책상, 우주 속 모든 원자는 단 1초도 버티지 못하고 붕괴해야 합니다.',
        plainAnchorText: '순식간에 원자핵과 충돌해 버립니다'
      },
      {
        id: 'beat-2',
        techId: 'schrodinger',
        heading: '2. 기타 줄을 동그랗게 감아 놓은 \'정상파\'',
        intuition:
          '자연이 이 파국을 피하는 방식은 놀랍도록 음악적입니다. 미시 세계에서 전자는 딱딱한 점 입자가 아니라 물결처럼 퍼진 파동의 성질을 띱니다. 기타 줄의 양 끝이 고정되어 있을 때 아무 진동이나 생기지 않고 딱 맞아떨어지는 화음(배음)만 울리듯, 원자핵 주위를 감싸는 전자파 역시 한 바퀴 돌아 제자리로 왔을 때 파동의 마루와 골이 어긋나지 않는 특정한 패턴만 살아남습니다. 서로 상쇄되지 않고 제자리에 안정적으로 머무는 이 파동 패턴 덕분에 전자는 더 이상 핵으로 추락하지 않습니다.',
        plainAnchorText: '특정한 패턴만 살아남습니다'
      },
      {
        id: 'beat-3',
        techId: 'born',
        heading: '3. \'어디를 지나가는가\' 대신 \'어디에 있을 법한가\'',
        intuition:
          '전자가 핵 주위에 퍼진 정상파라면, "지금 이 순간 전자는 정확히 몇 시 방향에 있나?"라는 질문부터 달라져야 합니다. 파동은 한 점에 찍혀 있지 않고 공간 전체에 짙고 옅게 퍼져 있기 때문입니다. 다만 우리가 측정 장비를 들이대 위치를 확인하는 순간, 전자는 파동이 짙게 깔린 곳일수록 자주, 옅은 곳일수록 드물게 한 점으로 포착됩니다. 수천 번 측정한 점들을 한 장에 겹쳐 찍어 보면, 선명한 원형 궤도가 아니라 중심과 특정 방향이 짙은 안개 구름이 드러납니다. 이것이 바로 오비탈(orbital)입니다.',
        plainAnchorText: '짙은 안개 구름이 드러납니다'
      },
      {
        id: 'beat-4',
        techId: 'nodes',
        heading: '4. 구형(1s)에서 아령(2p), 도넛·클로버(3d)까지 — 마디면의 조각',
        intuition:
          '오비탈의 모양이 모두 동그란 공처럼 생기지 않은 이유도 기타 줄의 배음으로 바로 이해할 수 있습니다. 가장 낮은 음(1s)에서는 줄 전체가 한 덩어리로 울려 사방이 고른 구형 구름이 됩니다. 하지만 에너지가 한 단계 올라가면(2p), 파동이 전혀 흔들리지 않고 멈춰 서는 \'마디면(node)\'이 가운데를 가로지르며 구름을 위아래 두 덩어리의 아령 모양으로 갈라놓습니다. 에너지가 더 높아지면(3d) 마디면이 두 개로 늘어나면서, 위아래 쌍극과 허리를 감싸는 도넛 고리나 네 잎 클로버 같은 정교한 3차원 입체 무늬가 조각됩니다.',
        plainAnchorText: '마디면(node)이 가운데를 가로지르며'
      },
      {
        id: 'beat-5',
        techId: 'uncertainty',
        heading: '5. 길을 못 그리는 건 현미경이 흐려서가 아니다',
        intuition:
          '흔히 "오비탈이 구름인 이유는 전자가 너무 빠르고 작아서 우리가 정확한 경로를 못 따라가기 때문"이라고 오해합니다. 하지만 진실은 훨씬 근본적입니다. 양자 세계에서는 입자의 위치를 좁혀 잡을수록 운동 방향과 속도가 본질적으로 넓게 퍼져 버립니다. 전자의 궤적이 구름 속에 숨어 있는 것이 아니라, 처음부터 선으로 그릴 수 있는 고전적 궤적이라는 개념 자체가 자연계에 존재하지 않는 것입니다. 확률의 구름은 우리의 무지가 아니라, 전자가 존재하는 가장 정확한 초상화입니다.',
        plainAnchorText: '고전적 궤적이라는 개념 자체가 자연계에 존재하지 않는 것입니다'
      }
    ],
    metrics: [
      { label: '고전 모델 붕괴 시간', value: '~10⁻¹¹ s', sub: '라모어 복사로 즉각 추락', tone: 'amber' },
      { label: '수소 보어 반지름 a₀', value: '0.529 Å', sub: '1s 최대 지름 확률 거리', tone: 'blue' },
      { label: '총 마디면 개수', value: 'n − 1', sub: '각마디 l + 지름마디 n−l−1', tone: 'purple' },
      { label: '불확정성 하한', value: '≥ ℏ / 2', sub: 'Δx·Δp 동시 확정 불가', tone: 'green' }
    ],
    compare: {
      left: {
        badge: '고전적 오해',
        title: '보어 / 행성 궤도 모형',
        tone: 'amber',
        points: [
          '전자를 단단한 구슬 입자로 보고 매끈한 원형 선로 위를 공전시킴',
          '가속 전하의 라모어 복사(10⁻¹¹초 붕괴)를 별도 금지 규칙으로만 덮음',
          '위치(r)와 운동량(p)이 매 순간 동시에 결정된 궤적을 가정',
          '화학 결합의 방향성(p 아령, d 클로버 각도)을 설명하지 못함'
        ]
      },
      right: {
        badge: '물리적 실재',
        title: '양자 오비탈 (확률 구름)',
        tone: 'blue',
        points: [
          '전자를 핵 주위 정상파 ψ(r,θ,φ)로 기술하고 |ψ|²를 확률 밀도로 해석',
          '정상 상태에서는 확률 분포가 시간 불변이라 복사 붕괴가 일어나지 않음',
          'Δx·Δp ≥ ℏ/2에 따라 궤적 대신 공간 확률 분포 자체가 실재',
          '마디면(n−1개)과 위상 부호(+, −)가 분자 결합 기하학을 정확히 예측'
        ]
      }
    },
    steps: [
      {
        num: '01',
        title: '기타 줄처럼 닫힌 정상파 조건',
        tone: 'blue',
        summary: '핵 주위 파동이 자기 자신과 상쇄되지 않으려면 정수 배 파장만 허용됩니다. 이 경계 조건이 에너지 준위 Eₙ = −13.6/n² eV를 불연속적으로 고정합니다.',
        refId: 'schrodinger'
      },
      {
        num: '02',
        title: '파동 진폭 ψ에서 확률 구름 |ψ|²로',
        tone: 'purple',
        summary: '양(+)과 음(−)의 위상을 지닌 파동함수 ψ의 절댓값 제곱 |ψ|²이 각 지점의 전자 발견 밀도를 정합니다. 구름의 밝기는 곧 전자가 자주 출현하는 영역입니다.',
        refId: 'born'
      },
      {
        num: '03',
        title: '마디면(Node)이 빚어내는 1s → 2p → 3d 기하학',
        tone: 'amber',
        summary: '총 마디 수(n−1)가 늘어나며 확률이 0인 평면·원뿔이 구름을 가릅니다. 아래 인터랙티브 시뮬레이터에서 오비탈과 마디면 강조를 직접 전환해 보세요.',
        refId: 'nodes'
      }
    ]
  };

  /** Orbital physics specifications for the interactive <v:figure> canvas */
  const ORBITALS = {
    '1s': {
      id: '1s',
      label: '1s (구형)',
      shortLabel: '1s',
      n: 1,
      l: 0,
      m: 0,
      totalNodes: 0,
      angularNodes: 0,
      radialNodes: 0,
      shapeName: '구형 대칭 (Spherical)',
      energy: '−13.60 eV',
      nodeSummary: '마디면 0개 (모든 방향에서 동일한 구형 밀도)',
      formula: 'ψ₁₀₀ ∝ e^(−r / a₀)',
      caption: '가장 낮은 에너지 상태. 방향 의존성도, 확률이 0으로 끊기는 마디면도 없어 핵을 중심으로 사방에 고른 공 모양 구름이 형성됩니다.'
    },
    '2pz': {
      id: '2pz',
      label: '2p_z (아령형 + 마디면)',
      shortLabel: '2p_z',
      n: 2,
      l: 1,
      m: 0,
      totalNodes: 1,
      angularNodes: 1,
      radialNodes: 0,
      shapeName: '아령형 쌍극 (Dumbbell)',
      energy: '−3.40 eV',
      nodeSummary: '각마디면 1개 — 적도 평면 z = 0 (위/아래 위상 반전 +, −)',
      formula: 'ψ₂₁₀ ∝ (r / a₀) e^(−r / 2a₀) cos θ',
      caption: '가운데 가로 평면(z = 0)에서 cos 90° = 0이 되어 전자가 발견될 확률이 정확히 0입니다. 이 마디면이 구름을 위(+)와 아래(−) 두 로브로 가릅니다.'
    },
    '3dz2': {
      id: '3dz2',
      label: '3d_z² (도넛 + 쌍극)',
      shortLabel: '3d_z²',
      n: 3,
      l: 2,
      m: 0,
      totalNodes: 2,
      angularNodes: 2,
      radialNodes: 0,
      shapeName: '쌍극 로브 + 적도 도넛 링',
      energy: '−1.51 eV',
      nodeSummary: '각마디면 2개 — 원뿔면 θ ≈ 54.7°, 125.3° (3cos²θ − 1 = 0)',
      formula: 'ψ₃₂₀ ∝ r² e^(−r / 3a₀) (3cos²θ − 1)',
      caption: '두 개의 원뿔 마디면이 위아래 로브(+)와 허리를 두르는 적도 도넛 고리(−)를 깔끔하게 분리합니다. 고전 궤도로는 절대 떠올릴 수 없는 파동 기하학입니다.'
    }
  };

  /** Faithful "Before" current Werkschaft .md rendering HTML (flat, cramped, mixed) */
  const BEFORE_MD_HTML = [
    '<h1>전자의 오비탈 운동 — 행성 궤도가 아니라 \'확률의 구름\'인 이유</h1>',
    '<p>우리가 처음 배우는 원자 그림은 태양계와 닮아 있습니다. 가운데 원자핵이 있고 전자가 타원 궤도를 따라 공전하는 모습이지만, 고전 전자기학의 라모어 공식(<code>P = q²a² / 6πε₀c³</code>)에 따르면 원운동은 가속 운동이므로 전자는 전자기파를 복사하며 약 <code>1.6×10⁻¹¹ s</code> 만에 나선형으로 핵에 추락해 붕괴해야 합니다. 따라서 고전적인 연속 궤도 모형으로는 안정된 원자의 존재 자체를 설명할 수 없습니다.</p>',
    '<h2>정상파와 슈뢰딩거 방정식, 그리고 보른 확률 밀도</h2>',
    '<p>미시 세계에서 전자는 점 입자가 아니라 파동의 성질을 띱니다. 기타 줄이 양 끝이 고정된 상태에서 정수 배 배음만 허용하듯, 쿨롱 퍼텐셜 <code>V(r) = -e²/(4πε₀r)</code> 하의 시간 독립 슈뢰딩거 방정식 <code>[-ℏ²/2m ∇² + V(r)]ψ = Eψ</code>의 유한하고 단일값인 해를 구하면 이산적인 고유 에너지 <code>Eₙ = -13.6/n² eV</code>만 허용됩니다. 이때 파동함수 <code>ψ(r,θ,φ) = Rₙₗ(r)Yₗᵐ(θ,φ)</code> 자체는 위상 부호(+, -)를 지닌 진폭이며, 보른(Born) 규칙에 따라 절댓값 제곱 <code>|ψ|²dV</code>이 특정 미소 부피에서 전자를 발견할 확률이 됩니다(<code>∫|ψ|²dV = 1</code>).</p>',
    '<h3>양자수 (n, l, mₗ)와 마디면, 오비탈 모양</h3>',
    '<p>에너지가 높아질수록 파동이 진동하지 않는 마디면(총 <code>n-1</code>개 = 각마디 <code>l</code> + 지름마디 <code>n-l-1</code>)이 생겨 구름의 기하학이 달라집니다.</p>',
    '<ul>',
    '<li><code>1s (n=1, l=0, m=0)</code>: 마디 0개, 모든 방향이 동일한 구형 대칭 구름 (<code>a₀ = 0.529 Å</code>).</li>',
    '<li><code>2p_z (n=2, l=1, m=0)</code>: <code>z=0</code> 적도 평면이 각마디 1개로 작용해 위(+)·아래(-) 아령 모양 형성.</li>',
    '<li><code>3d_z² (n=3, l=2, m=0)</code>: <code>3cos²θ - 1 = 0</code>(<code>θ ≈ 54.7°, 125.3°</code>) 원뿔 마디면 2개가 쌍극과 적도 도넛 고리를 분리.</li>',
    '</ul>',
    '<pre><code># 현행 .md 에서는 인터랙티브 오비탈 시각화 없이 텍스트/ASCII로만 묘사됨\n' +
    '   1s: ( O )        2p_z: (+) / ---z=0--- / (-)        3d_z2: (+) / (===-===) / (+)</code></pre>',
    '<h3>불확정성 원리와 \'궤적\'의 부재</h3>',
    '<p>흔히 전자가 너무 빨라 경로를 못 본다고 생각하지만, 하이젠베르크 불확정성 원리(<code>Δx·Δp ≥ ℏ/2</code>, 교환자 <code>[x̂, p̂] = iℏ</code>)에 의해 위치와 운동량은 동시에 날카로운 값을 가질 수 없습니다. 즉 \'궤적\'은 측정하지 못한 것이 아니라 물리적으로 정의되지 않으며, 확률의 구름이 전자의 실제 상태입니다.</p>',
    '<blockquote><p>참고: 현행 Werkschaft <code>.md</code> 렌더러는 <code>h1..h6 { font-size: inherit }</code>, <code>6px</code> 문단 간격, <code>word-break: normal</code>, 최대 폭 제한 없음 규칙을 사용하므로 긴 개념 설명과 수식이 한 덩어리 벽처럼 보입니다.</p></blockquote>'
  ].join('\n');

  /** Proposed <ws:view> + inner-Markdown DSL snippets (body-child text for T1 graceful degradation) */
  const DSL_SNIPPETS = {
    before: `<!-- 현행 Markdown (태그 없음) -->
# 전자의 오비탈 운동 — 행성 궤도가 아니라 '확률의 구름'인 이유

우리가 처음 배우는 원자 그림은 태양계와 닮아 있습니다. ...
고전 전자기학의 라모어 공식(\`P = q²a² / 6πε₀c³\`)에 따르면 ...
약 \`1.6×10⁻¹¹ s\` 만에 핵에 추락해야 합니다.

## 정상파와 슈뢰딩거 방정식 ...
(문제: 제목·본문 크기 동일, 직관과 수식이 한 문단에 뒤섞여 인지 부하가 큼)`,

    a: `<ws:view>
  <v:article title="전자의 오비탈 운동 — '확률의 구름'인 이유" notes="margin">
    <p>
      고전 전자기학대로라면 가속하는 전자는 빛을 내뿜으며
      순식간에 원자핵과 충돌해 버립니다.<v:note id="larmor" label="1" tone="amber">
        **라모어 복사 붕괴** · \`P = q²a² / 6πε₀c³\`
        수소 원자 반지름에서 \`τ ≈ 1.6×10⁻¹¹ s\` 만에 핵으로 추락합니다.
      </v:note>
    </p>

    <v:figure kind="orbital-sim" default="2pz" caption="오비탈과 마디면을 직접 전환해 보세요.">
      1s(구형), 2p_z(아령형 + z=0 마디면), 3d_z²(쌍극+도넛) 확률 구름 시각화
    </v:figure>

    <!-- T1 호환: 구버전 렌더러는 <v:note> 내부 마크다운 본문을 인라인 각주로 그대로 표시 -->
  </v:article>
</ws:view>`,

    b: `<ws:view>
  <v:article title="전자의 오비탈 운동 — '확률의 구름'인 이유">
    <p>
      전자는 선명한 궤도가 아니라
      <v:term id="born" chip="|ψ|²" tone="purple">
        **보른 확률 밀도** · \`P(r,θ,φ)dV = |ψ|²dV\`
        파동함수 ψ의 절댓값 제곱이 단위 부피당 발견 확률을 결정합니다.
      </v:term>로
      표현되는 짙은 안개 구름입니다.
    </p>
    <p>
      에너지가 올라가면
      <v:term id="nodes" chip="n, l, mₗ" tone="green">
        **양자수와 마디면** · \`N_total = n − 1\` (각마디 \`l\`, 지름마디 \`n−l−1\`)
        확률이 정확히 0인 마디면이 구형 → 아령 → 도넛 모양을 조각합니다.
      </v:term>이 구름을 가릅니다.
    </p>
    <!-- T1 호환: 칩의 body-child 텍스트가 일반 괄호 설명으로 degrade 가능 -->
  </v:article>
</ws:view>`,

    c: `<ws:view>
  <v:article title="전자의 오비탈 운동 — '확률의 구름'인 이유" depth-control="true">
    <p>
      기타 줄이 정수 배 배음만 울리듯, 핵 주위 전자파도 마루와 골이 맞물리는
      특정한 정상파 패턴만 살아남습니다.
    </p>
    <v:deep summary="수식·원리 깊게 보기: 슈뢰딩거 정상파와 에너지 양자화" badge="Ĥψ = Eψ" tone="blue">
      \`[-ℏ²/2m ∇² - e²/(4πε₀r)] ψ = Eψ\`  →  \`Eₙ = -13.6 / n² eV\`

      쿨롱 퍼텐셜 하의 정상 상태에서는 \`|ψ|²\`가 시간에 무관하므로
      복사 에너지 손실이 발생하지 않습니다.
    </v:deep>

    <!-- 전역 깊이 토글(직관만 / 표준 / 심화 전체)이 모든 <v:deep> 블록을 일괄 제어 -->
  </v:article>
</ws:view>`,

    d: `<ws:view>
  <v:split ratio="3:2" narrow="pill-switch" sync="hover">
    <v:beat id="beat-4" tone="green">
      <v:prose>
        ### 4. 마디면이 조각하는 1s → 2p → 3d
        에너지가 올라가면 파동이 멈춰 서는 **마디면**이 구름을 가릅니다.
      </v:prose>
      <v:rigor title="양자수 (n, l, mₗ)와 마디 수">
        \`N_total = n − 1\` (각마디 \`l\`, 지름마디 \`n − l − 1\`)
        <v:kv k="1s (1,0,0)" v="마디 0 · 구형" />
        <v:kv k="2p_z (2,1,0)" v="각마디 1 · z = 0 평면" tone="amber" />
        <v:kv k="3d_z² (3,2,0)" v="각마디 2 · θ = 54.7° 원뿔" tone="purple" />
      </v:rigor>
    </v:beat>
  </v:split>
</ws:view>`,

    e: `<ws:view>
  <v:lead eyebrow="QUANTUM MECHANICS" title="전자의 오비탈 운동 — '확률의 구름'인 이유">
    전자는 행성처럼 공전하는 구슬이 아니라, 핵 주위 정상파가 만드는 3차원 확률 구름입니다.
  </v:lead>

  <v:metric cols="4">
    <v:stat label="고전 붕괴 시간" value="~10⁻¹¹ s" sub="라모어 복사" tone="amber" />
    <v:stat label="보어 반지름 a₀" value="0.529 Å" sub="1s 최대 확률" tone="blue" />
    <v:stat label="총 마디 개수" value="n − 1" sub="각 l + 지름 n−l−1" tone="purple" />
    <v:stat label="불확정성 하한" value="≥ ℏ / 2" sub="Δx·Δp" tone="green" />
  </v:metric>

  <v:compare left-title="고전 보어 궤도 (오해)" right-title="양자 오비탈 (실재)">
    <!-- 좌/우 대조 항목 -->
  </v:compare>

  <v:steps>
    <v:step n="01" title="닫힌 정상파 조건">...</v:step>
    <v:step n="02" title="파동 진폭에서 |ψ|² 구름으로">...</v:step>
    <v:step n="03" title="마디면이 만드는 1s → 2p → 3d">
      <v:figure kind="orbital-sim" default="2pz">...</v:figure>
    </v:step>
  </v:steps>

  <v:footnotes backlink="true">
    <!-- [1]~[5] 수식·증명 백링크 인덱스 -->
  </v:footnotes>
</ws:view>`
  };

  function ok(data) {
    return { ok: true, data: data, meta: API_META };
  }

  function err(code, message) {
    return { ok: false, error: { code: code, message: message }, meta: API_META };
  }

  const techMap = Object.create(null);
  TECH_ITEMS.forEach(function (item) {
    techMap[item.id] = item;
  });

  const WsArticleMockApi = {
    getPrototypes: function () {
      return ok(PROTOTYPES.slice());
    },
    getArticle: function () {
      return ok(ARTICLE);
    },
    getTechItems: function () {
      return ok(TECH_ITEMS.slice());
    },
    getTechById: function (id) {
      if (!techMap[id]) return err('NOT_FOUND', 'Unknown technical layer: ' + id);
      return ok(techMap[id]);
    },
    getBeforeMarkdownHtml: function () {
      return ok({ html: BEFORE_MD_HTML });
    },
    getOrbitals: function () {
      return ok(ORBITALS);
    },
    getOrbitalSpec: function (id) {
      if (!ORBITALS[id]) return err('NOT_FOUND', 'Unknown orbital: ' + id);
      return ok(ORBITALS[id]);
    },
    getDslSnippet: function (protoId) {
      if (!Object.prototype.hasOwnProperty.call(DSL_SNIPPETS, protoId)) {
        return err('NOT_FOUND', 'Unknown prototype id: ' + protoId);
      }
      return ok({ protoId: protoId, source: DSL_SNIPPETS[protoId] });
    }
  };

  global.WsArticleMockApi = WsArticleMockApi;
})(window);
