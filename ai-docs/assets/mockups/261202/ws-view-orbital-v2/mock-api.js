/**
 * mock-api.js — Synchronous in-memory fixture & API contract adapter for
 * Werkschaft <ws:view> Orbital Articles v2 (Dyslexia-Friendly Synthesis).
 *
 * Zero lazy network fetches so the whiteboard sandbox iframe never fails past
 * the 15-minute capability TTL.
 */
(function (global) {
  'use strict';

  const META = {
    contract: 'ws-view-article/v2-synthesis',
    compatTier: 'T1 (body-child fallback)',
    articleId: 'orbital-probability-cloud-v2'
  };

  /** Owner's verbatim Before -> After benchmark */
  const BENCHMARK = {
    beforeTitle: '기존 줄글 서술 (비유 + 수식 혼재)',
    beforeStats: ['한 문단 239자 벽', '핵심 모순이 문장 끝에 매몰', '시선 고정점 없음'],
    beforeText:
      '우리가 처음 배우는 원자 그림은 태양계와 닮아 있습니다. 가운데 원자핵이 있고, 전자가 매끈한 타원 레일을 따라 쉼 없이 공전하는 모습이죠. 하지만 이 익숙한 그림에는 치명적인 역설이 숨어 있습니다. 전기를 띤 입자가 방향을 꺾어 원운동을 하면 빛(전자기파)을 내뿜으며 에너지를 잃게 되고, 그 결과 전자는 나선형으로 안쪽으로 말려 들어가 순식간에 원자핵과 충돌해 버립니다. 고전 물리학대로라면 우리 몸과 책상, 우주 속 모든 원자는 단 1초도 버티지 못하고 붕괴해야 합니다.',
    afterTitle: 'v2 개조식 + 시맨틱 강조 + 호버 칩 + 심화 레일',
    afterStats: ['1줄 1개념 스캔', '위험 결론 즉각 포착', '수식은 호버·레일로 분리'],
    afterBlocks: [
      {
        lead: '보통 원자의 그림을 상상하면 태양계를 떠올립니다.',
        bullets: [
          '중심의 원자핵',
          '타원 레일을 따라 공전하는 전자'
        ]
      },
      {
        lead: '그러나 여기엔 역설이 있습니다:',
        bullets: [
          '전자는 방향을 꺾으며 원운동을 할 때 에너지를 잃으며 빛을 뿜어냅니다 {{term:larmor}}',
          '에너지를 잃은 전자는 {{em:danger|원자핵과 충돌하게 됩니다}}.'
        ]
      }
    ],
    deepId: 'larmor'
  };

  /** Inline Knowledge Chips (<v:term>) — auto-float on hover, click pins */
  const TERMS = {
    larmor: {
      id: 'larmor',
      label: '라모르 복사',
      tag: 'P ∝ a²',
      tone: 'amber',
      title: '라모르 복사 (Larmor Radiation)',
      definition: '가속하는 전하가 전자기파 형태로 에너지를 연속 방출하는 고전 전자기학 법칙.',
      formulaHtml:
        '<span class="m-var">P</span> <span class="m-op">=</span> ' +
        '<span class="m-frac"><span class="m-num"><span class="m-var">q</span><sup>2</sup><span class="m-var">a</span><sup>2</sup></span>' +
        '<span class="m-den">6<span class="m-sym">π</span><span class="m-sym">ε</span><sub>0</sub><span class="m-var">c</span><sup>3</sup></span></span>' +
        '<span class="m-sep">,&nbsp;</span>' +
        '<span class="m-sym">τ</span> <span class="m-op">≈</span> 1.6<span class="m-op">×</span>10<sup>−11</sup><span class="m-unit">s</span>',
      miniSvg: 'spiral'
    },
    standing: {
      id: 'standing',
      label: '드브로이 정상파',
      tag: '2πr = nλ',
      tone: 'blue',
      title: '드브로이 정상파 조건 (Standing Wave)',
      definition: '핵 둘레에 정수 배 파장이 들어맞을 때만 보강 간섭으로 유지되는 안정 파동 상태.',
      formulaHtml:
        '2<span class="m-sym">π</span><span class="m-var">r</span> <span class="m-op">=</span> ' +
        '<span class="m-var">n</span><span class="m-sym">λ</span>' +
        '<span class="m-sep">,&nbsp;&nbsp;</span>' +
        '<span class="m-sym">λ</span> <span class="m-op">=</span> ' +
        '<span class="m-frac"><span class="m-num"><span class="m-var">h</span></span><span class="m-den"><span class="m-var">p</span></span></span>',
      miniSvg: 'standing'
    },
    born: {
      id: 'born',
      label: '확률 밀도 |ψ|²',
      tag: 'Born 규칙',
      tone: 'purple',
      title: '보른 확률 밀도 (Born Rule)',
      definition: '파동함수 ψ의 절댓값 제곱 |ψ|²이 특정 미소 공간에서 전자를 발견할 확률을 결정.',
      formulaHtml:
        '<span class="m-var">P</span>(<span class="m-var">r</span>,<span class="m-sym">θ</span>,<span class="m-sym">φ</span>)<span class="m-var">dV</span>' +
        ' <span class="m-op">=</span> |<span class="m-sym">ψ</span>|<sup>2</sup><span class="m-var">dV</span>',
      miniSvg: 'born'
    },
    nodes: {
      id: 'nodes',
      label: '마디면 Node',
      tag: '|ψ|² = 0',
      tone: 'amber',
      title: '마디면 (Nodal Surface)',
      definition: '파동의 위상이 +에서 −로 반전되며 전자 발견 확률이 정확히 0이 되는 경계면.',
      formulaHtml:
        '<span class="m-var">N</span><sub>total</sub> <span class="m-op">=</span> <span class="m-var">n</span> <span class="m-op">−</span> 1' +
        '<span class="m-sep">&nbsp;(</span><span class="m-var">l</span> 각마디 <span class="m-op">+</span> ' +
        '<span class="m-var">n</span><span class="m-op">−</span><span class="m-var">l</span><span class="m-op">−</span>1 지름<span class="m-sep">)</span>',
      miniSvg: 'nodes'
    },
    quantum: {
      id: 'quantum',
      label: '양자수 (n,l,mₗ)',
      tag: '정수 좌표',
      tone: 'green',
      title: '양자수 삼중항 (n, l, mₗ)',
      definition: '주양자수 n(크기·에너지), 방위 l(모양), 자기 mₗ(공간 배향)이 오비탈을 유일 결정.',
      formulaHtml:
        '<span class="m-var">n</span> <span class="m-op">≥</span> 1' +
        '<span class="m-sep">,&nbsp;</span>0 <span class="m-op">≤</span> <span class="m-var">l</span> <span class="m-op">≤</span> <span class="m-var">n</span><span class="m-op">−</span>1' +
        '<span class="m-sep">,&nbsp;</span>|<span class="m-var">m</span><sub><span class="m-var">l</span></sub>| <span class="m-op">≤</span> <span class="m-var">l</span>',
      miniSvg: 'quantum'
    },
    uncertainty: {
      id: 'uncertainty',
      label: '불확정성 원리',
      tag: 'Δx·Δp ≥ ℏ/2',
      tone: 'blue',
      title: '하이젠베르크 불확정성 원리',
      definition: '위치와 운동량은 동시에 날카로운 값을 가질 수 없어 고전적 궤적 자체가 정의 불가.',
      formulaHtml:
        '<span class="m-sym">Δ</span><span class="m-var">x</span> · <span class="m-sym">Δ</span><span class="m-var">p</span>' +
        ' <span class="m-op">≥</span> <span class="m-frac"><span class="m-num"><span class="m-sym">ℏ</span></span><span class="m-den">2</span></span>',
      miniSvg: 'uncertainty'
    }
  };

  /** Indented Deep Rails (<v:deep>) — strict rigor, zero prose repetition */
  const DEEPS = {
    larmor: {
      id: 'larmor',
      tone: 'amber',
      summary: '고전 전자기학 붕괴 계산 — 라모어 복사 출력과 수명',
      badge: 'τ ≈ 1.6×10⁻¹¹ s',
      equationHtml:
        '<span class="m-var">P</span> <span class="m-op">=</span> ' +
        '<span class="m-frac"><span class="m-num"><span class="m-var">q</span><sup>2</sup><span class="m-var">a</span><sup>2</sup></span>' +
        '<span class="m-den">6<span class="m-sym">π</span><span class="m-sym">ε</span><sub>0</sub><span class="m-var">c</span><sup>3</sup></span></span>' +
        '<span class="m-sep">,&nbsp;&nbsp;</span>' +
        '<span class="m-sym">τ</span><sub>collapse</sub> <span class="m-op">≈</span> 1.6 <span class="m-op">×</span> 10<sup>−11</sup> <span class="m-unit">s</span>',
      notes: [
        '보어 반지름 r ≈ 0.529 Å에서 구심가속도는 a ≈ 9.0 × 10²² m/s²에 도달합니다.',
        '복사 출력 P ∝ a²이므로 연속 궤도 모델에서는 에너지가 10⁻¹¹초 내에 고갈됩니다.'
      ],
      kv: [
        { k: '구심 가속도 a', v: '9.0 × 10²² m/s²', mono: true },
        { k: '고전 붕괴 수명 τ', v: '1.6 × 10⁻¹¹ s', mono: true, tone: 'amber' },
        { k: '결론', v: '연속 원궤도 안정해 부재', tone: 'red' }
      ]
    },
    schrodinger: {
      id: 'schrodinger',
      tone: 'blue',
      summary: '시간 독립 슈뢰딩거 방정식과 보른 확률 정규화',
      badge: 'Ĥψ = Eψ · |ψ|²',
      equationHtml:
        '<span class="m-op">[</span><span class="m-op">−</span>' +
        '<span class="m-frac"><span class="m-num"><span class="m-sym">ℏ</span><sup>2</sup></span><span class="m-den">2<span class="m-var">m</span></span></span>' +
        '<span class="m-sym">∇</span><sup>2</sup> <span class="m-op">−</span> ' +
        '<span class="m-frac"><span class="m-num"><span class="m-var">e</span><sup>2</sup></span><span class="m-den">4<span class="m-sym">π</span><span class="m-sym">ε</span><sub>0</sub><span class="m-var">r</span></span></span>' +
        '<span class="m-op">]</span><span class="m-sym">ψ</span> <span class="m-op">=</span> <span class="m-var">E</span><span class="m-sym">ψ</span>' +
        '<span class="m-sep">,&nbsp;&nbsp;</span>' +
        '<span class="m-sym">∫</span><sub>all</sub> |<span class="m-sym">ψ</span>|<sup>2</sup><span class="m-var">dV</span> <span class="m-op">=</span> 1',
      notes: [
        '쿨롱 퍼텐셜 하에서 단일값·유한 경계 조건을 부과하면 이산 고유 에너지 Eₙ = −13.6/n² eV만 허용됩니다.',
        '정상 상태(stationary state)의 시간 인자 e^(−iEt/ℏ)는 |ψ|²에서 소거되므로 전하 밀도가 시간에 무관하며 복사가 일어나지 않습니다.'
      ],
      kv: [
        { k: '변수 분리', v: 'ψₙₗₘ(r,θ,φ) = Rₙₗ(r)·Yₗᵐ(θ,φ)', mono: true, tone: 'purple' },
        { k: '고유 에너지 Eₙ', v: '−13.6 / n² eV', mono: true, tone: 'blue' },
        { k: '오비탈 등치면', v: '누적 발견 확률 90% 경계', tone: 'green' }
      ]
    },
    nodes: {
      id: 'nodes',
      tone: 'purple',
      summary: '양자수 (n, l, mₗ) 제약과 각·지름 마디면 공식',
      badge: 'N = n − 1',
      equationHtml:
        '<span class="m-var">N</span><sub>total</sub> <span class="m-op">=</span> <span class="m-var">n</span> <span class="m-op">−</span> 1' +
        '<span class="m-sep">&nbsp;&nbsp;|&nbsp;&nbsp;</span>' +
        '<span class="m-var">N</span><sub>angular</sub> <span class="m-op">=</span> <span class="m-var">l</span>' +
        '<span class="m-sep">,&nbsp;</span>' +
        '<span class="m-var">N</span><sub>radial</sub> <span class="m-op">=</span> <span class="m-var">n</span> <span class="m-op">−</span> <span class="m-var">l</span> <span class="m-op">−</span> 1',
      notes: [
        '구면조화함수 Yₗᵐ(θ,φ)의 영점 집합이 각마디면(평면·원뿔)을 만들고, 양쪽에서 ψ의 위상 부호(+, −)가 뒤집힙니다.',
        '마디 수가 늘어날수록 파동 곡률(|∇ψ|²)이 커져 운동 에너지가 단계적으로 상승합니다.'
      ],
      kv: [
        { k: '1s · (1, 0, 0)', v: '마디 0 (구형 대칭)', mono: true, tone: 'blue' },
        { k: '2p_z · (2, 1, 0)', v: '각마디 1 (z = 0 평면)', mono: true, tone: 'amber' },
        { k: '3d_z² · (3, 2, 0)', v: '각마디 2 (θ = 54.7°, 125.3° 원뿔)', mono: true, tone: 'purple' }
      ]
    },
    uncertainty: {
      id: 'uncertainty',
      tone: 'green',
      summary: '비교환 연산자 [x̂, p̂] = iℏ와 궤적 비존재 증명',
      badge: 'Δx·Δp ≥ ℏ/2',
      equationHtml:
        '<span class="m-op">[</span><span class="m-var">x̂</span>, <span class="m-var">p̂</span><span class="m-op">]</span>' +
        ' <span class="m-op">=</span> <span class="m-var">i</span><span class="m-sym">ℏ</span>' +
        '<span class="m-sep">&nbsp;&nbsp;⇒&nbsp;&nbsp;</span>' +
        '<span class="m-sym">Δ</span><span class="m-var">x</span> · <span class="m-sym">Δ</span><span class="m-var">p</span>' +
        ' <span class="m-op">≥</span> <span class="m-frac"><span class="m-num"><span class="m-sym">ℏ</span></span><span class="m-den">2</span></span>',
      notes: [
        'Δx ~ a₀(5.3×10⁻¹¹ m)로 국한하면 최소 운동량 폭 Δp ≥ 1.0×10⁻²⁴ kg·m/s가 강제되어 원자 반경 수준의 퍼짐이 불가피합니다.',
        '위치와 운동량의 공통 고유상태가 존재하지 않으므로, 고전적 궤적 (x(t), p(t))는 측정 오차가 아니라 수학적·물리적 비존재입니다.'
      ],
      kv: [
        { k: '교환자', v: '[x̂, p̂] = iℏ ≠ 0', mono: true, tone: 'purple' },
        { k: '하한 상수 ℏ/2', v: '5.27 × 10⁻³⁵ J·s', mono: true },
        { k: '핵심 해석', v: '관측 한계가 아닌 궤적의 비존재', tone: 'green' }
      ]
    }
  };

  /** Embedded <v:mermaid> Causal Flowchart nodes & scenes (shipped ws-view visual language) */
  const MERMAID_FLOW = {
    title: '왜 고전 궤도는 무너지고 양자 정상파는 버티는가?',
    scenes: [
      { id: 'all', label: '전체 비교', focus: ['c1', 'c2', 'c3', 'q1', 'q2', 'q3'] },
      { id: 'classical', label: '고전 붕괴 경로', focus: ['c1', 'c2', 'c3'] },
      { id: 'quantum', label: '양자 정상파 해법', focus: ['q1', 'q2', 'q3'] }
    ],
    nodes: [
      {
        id: 'c1',
        track: 'classical',
        step: 0,
        title: '원운동 (가속 전하)',
        badge: '고전 전제',
        summary: '방향 전환 = 지속적 구심가속',
        tone: 'amber',
        detail: '속력이 일정해도 속도 벡터가 매 순간 꺾이므로, 고전 전자기학에서는 강한 가속 운동입니다.'
      },
      {
        id: 'c2',
        track: 'classical',
        step: 1,
        title: '라모르 복사 손실',
        badge: 'P ∝ a²',
        summary: '전자기파 방출로 에너지 유출',
        tone: 'amber',
        detail: '가속하는 전하는 빛을 뿜으며 궤도 에너지를 잃고 반지름이 계속 줄어듭니다.'
      },
      {
        id: 'c3',
        track: 'classical',
        step: 2,
        title: '10⁻¹¹초 내 핵 붕괴',
        badge: '모순 발생',
        summary: '나선 추락 → 안정된 원자 불가',
        tone: 'red',
        detail: '수소 원자는 약 1.6×10⁻¹¹초 만에 붕괴해야 하므로, 현실의 안정된 물질을 설명하지 못합니다.'
      },
      {
        id: 'q1',
        track: 'quantum',
        step: 0,
        title: '전자 파동 (2πr = nλ)',
        badge: '양자 전환',
        summary: '입자 궤도 대신 닫힌 파동',
        tone: 'blue',
        detail: '전자를 핵 둘레를 감싸는 물질파로 보면, 정수 배 파장이 들어맞는 상태만 보강 간섭으로 남습니다.'
      },
      {
        id: 'q2',
        track: 'quantum',
        step: 1,
        title: '정상파 경계 조건',
        badge: 'Ĥψ = Eψ',
        summary: '이산 에너지 Eₙ · 시간 불변 밀도',
        tone: 'purple',
        detail: '허용된 고유 상태에서는 |ψ|²가 시간에 무관하므로 복사 에너지 손실이 0이 됩니다.'
      },
      {
        id: 'q3',
        track: 'quantum',
        step: 2,
        title: '안정 오비탈 구름',
        badge: '물리적 실재',
        summary: '1s · 2p · 3d 확률 분포 유지',
        tone: 'green',
        detail: '바닥 상태(n=1) 이하로 내려갈 정상파가 없어 원자는 영구적으로 안정 상태를 유지합니다.'
      }
    ]
  };

  /** Embedded <v:compare> / <v:cards> 2-column crisp contrast */
  const COMPARE_CARDS = {
    left: {
      title: '보어 궤도',
      badge: '오해',
      tone: 'amber',
      bullets: [
        '전자를 점 구슬로 보고 원형 선로 위를 공전시킴',
        '가속 복사(10⁻¹¹초 붕괴)를 별도 금지 규칙으로 덮음',
        '매 순간 위치와 속도가 확정된 궤적을 가정',
        '2p 아령·3d 도넛 같은 화학 결합 방향을 설명 불가'
      ]
    },
    right: {
      title: '오비탈 구름',
      badge: '실제',
      tone: 'blue',
      bullets: [
        '전자를 핵 주위 정상파 ψ(r,θ,φ)로 기술',
        '정상 상태는 |ψ|²가 시간 불변이라 복사 붕괴 없음',
        'Δx·Δp ≥ ℏ/2에 따라 공간 확률 밀도 자체가 실재',
        '마디면(n−1개)과 위상 부호가 분자 기하학을 예측'
      ]
    }
  };

  /** Full 4-Beat Synthesis Article (Crisp scannable bullets + semantic <v:em> + <v:term> + <v:deep>) */
  const ARTICLE = {
    eyebrow: 'WS:VIEW v2 SYNTHESIS · DYSLEXIA-FRIENDLY EDITORIAL',
    title: '전자의 오비탈 운동 — 행성 궤도가 아니라 \'확률의 구름\'인 이유',
    subtitle: '장황한 비유 대신 핵심 원리를 간결한 개조식으로 읽고, 필요한 수식만 호버 칩과 심화 레일로 즉시 확인합니다.',
    beats: [
      {
        id: 'beat-1',
        num: '01',
        title: '태양계 모형의 치명적 역설',
        blocks: BENCHMARK.afterBlocks,
        deepId: 'larmor',
        embedAfter: 'mermaid'
      },
      {
        id: 'beat-2',
        num: '02',
        title: '원자가 무너지지 않는 이유 — 닫힌 정상파와 확률 구름',
        blocks: [
          {
            lead: '핵으로 추락하지 않는 해답은 전자를 입자가 아닌 파동으로 보는 데 있습니다:',
            bullets: [
              '핵 둘레를 한 바퀴 감았을 때 마루와 골이 딱 맞물리는 {{em:accent|정상파 패턴}}만 살아남습니다 {{term:standing}}',
              '이 상태에서는 전하 분포가 시간에 따라 변하지 않아 에너지를 잃지 않습니다',
              '우리가 그릴 수 있는 것은 궤도(선)가 아니라 발견 가능성이 퍼진 {{em:ok|3차원 확률 구름}}입니다 {{term:born}}'
            ]
          }
        ],
        deepId: 'schrodinger',
        embedAfter: 'compare'
      },
      {
        id: 'beat-3',
        num: '03',
        title: '1s → 2p → 3d, 모양을 조각하는 마디면',
        blocks: [
          {
            lead: '오비탈이 공에서 아령·도넛으로 분화되는 기준은 단 두 가지입니다:',
            bullets: [
              '에너지가 높아질수록 발견 확률이 정확히 0인 {{em:warn|마디면(Node)}}이 하나씩 늘어납니다 {{term:nodes}}',
              '세 정수 좌표가 오비탈의 크기·모양·공간 방향을 완전히 결정합니다 {{term:quantum}}',
              '1s(마디 0 · 구형) → 2p_z(마디 1 · 아령형) → 3d_z²(마디 2 · 쌍극+도넛)로 모양이 갈라집니다'
            ]
          }
        ],
        deepId: 'nodes',
        embedAfter: 'orbital'
      },
      {
        id: 'beat-4',
        num: '04',
        title: '궤적을 못 그리는 건 현미경 탓이 아니다',
        blocks: [
          {
            lead: '확률 구름은 "몰라서 흐리게 그린 그림"이 아닙니다:',
            bullets: [
              '위치를 원자 크기 안으로 좁히면 운동량의 폭이 필연적으로 넓어집니다 {{term:uncertainty}}',
              '전자의 경로가 숨겨진 것이 아니라 {{em:accent|고전적 \'궤적\' 개념 자체가 존재하지 않습니다}}'
            ]
          }
        ],
        deepId: 'uncertainty',
        embedAfter: 'callout'
      }
    ],
    callout: {
      tone: 'green',
      title: '한 줄 정리 (<v:callout>)',
      text: '원자 속 전자는 선로를 도는 구슬이 아니라, 정상파 경계 조건과 마디면이 조각한 3차원 확률 구름으로 존재합니다.'
    }
  };

  /** Orbital specifications for the embedded <v:figure> canvas */
  const ORBITALS = {
    '1s': {
      id: '1s',
      label: '1s (구형)',
      n: 1, l: 0, m: 0,
      totalNodes: 0, angularNodes: 0, radialNodes: 0,
      shapeName: '구형 대칭 (Spherical)',
      energy: '−13.60 eV',
      nodeSummary: '마디면 0개 · 원점 제외 전 공간 |ψ|² > 0',
      formula: 'ψ₁₀₀ ∝ e^(−r / a₀)',
      caption: '가장 낮은 바닥 상태(n=1). 마디면이 없어 사방이 고른 공 모양 확률 구름을 이룹니다.'
    },
    '2pz': {
      id: '2pz',
      label: '2p_z (아령형 + 마디면)',
      n: 2, l: 1, m: 0,
      totalNodes: 1, angularNodes: 1, radialNodes: 0,
      shapeName: '아령형 쌍극 (Dumbbell)',
      energy: '−3.40 eV',
      nodeSummary: '각마디면 1개 · 적도 평면 z = 0 (위 + / 아래 − 반전)',
      formula: 'ψ₂₁₀ ∝ (r / a₀) e^(−r / 2a₀) cos θ',
      caption: 'z = 0 마디면에서 발견 확률이 정확히 0이 되며, 구름이 위(+)와 아래(−) 두 로브로 나뉩니다.'
    },
    '3dz2': {
      id: '3dz2',
      label: '3d_z² (도넛 + 쌍극)',
      n: 3, l: 2, m: 0,
      totalNodes: 2, angularNodes: 2, radialNodes: 0,
      shapeName: '쌍극 로브 + 적도 도넛 링',
      energy: '−1.51 eV',
      nodeSummary: '각마디면 2개 · 원뿔면 θ = 54.7° / 125.3° (3cos²θ − 1 = 0)',
      formula: 'ψ₃₂₀ ∝ r² e^(−r / 3a₀) (3cos²θ − 1)',
      caption: '두 원뿔 마디면이 위아래 로브(+)와 허리 도넛 고리(−)를 깔끔하게 분리합니다.'
    }
  };

  /** Concise, model-friendly <ws:view> DSL snippets */
  const DSL_SNIPPETS = {
    synthesis: `<ws:view>
  <v:article title="전자의 오비탈 운동 — '확률의 구름'인 이유" depth-lock="true">
    ### 01. 태양계 모형의 치명적 역설
    보통 원자의 그림을 상상하면 태양계를 떠올립니다.
    - 중심의 원자핵
    - 타원 레일을 따라 공전하는 전자

    그러나 여기엔 역설이 있습니다:
    - 전자는 원운동 시 에너지를 잃으며 빛을 뿜어냅니다 <v:term label="라모르 복사" tone="amber">
        \`P = q²a² / 6πε₀c³\`, \`τ ≈ 1.6×10⁻¹¹ s\` — 가속 전하의 연속 복사 손실.
      </v:term>
    - 에너지를 잃은 전자는 <v:em tone="danger">원자핵과 충돌하게 됩니다</v:em>.

    <v:deep summary="고전 전자기학 붕괴 계산" badge="τ ≈ 1.6×10⁻¹¹ s" tone="amber">
      \`P = q²a² / 6πε₀c³\` · 보어 반지름에서 구심가속도 \`9.0×10²² m/s²\`
      <v:kv k="고전 붕괴 수명 τ" v="1.6 × 10⁻¹¹ s" mono tone="amber" />
    </v:deep>

    <!-- 기존 shipped <ws:view> 도식 프리미티브 자연 결합 -->
    <v:mermaid title="고전 붕괴 vs 양자 정상파 경로">
      flowchart LR
        C1[원운동] --> C2[라모르 복사] --> C3[10⁻¹¹초 붕괴]
        Q1[전자 파동] --> Q2[정상파 조건] --> Q3[안정 오비탈]
      <v:scene label="고전 붕괴" focus="C1,C2,C3" />
      <v:scene label="양자 해법" focus="Q1,Q2,Q3" />
    </v:mermaid>

    <v:split cols="1:1">
      <v:card title="보어 궤도" badge="오해" tone="amber">...</v:card>
      <v:card title="오비탈 구름" badge="실제" tone="blue">...</v:card>
    </v:split>

    <v:figure kind="orbital-sim" default="2pz" nodes="true">
      1s(구형), 2p_z(아령형+마디면), 3d_z²(도넛+쌍극) 확률 구름 시각화
    </v:figure>
  </v:article>
</ws:view>`,

    compare: `<!-- 원문 비교: 같은 물리 사실을 모델이 최소 토큰으로 구조화 -->
<!-- BEFORE (239자 밀집 줄글 — 핵심 모순이 4번째 문장 끝에 매몰) -->
우리가 처음 배우는 원자 그림은 태양계와 닮아 있습니다. ... (긴 문단)

<!-- AFTER (<v:em> + <v:term> + <v:deep> — 1초 스캔 + 온디맨드 수식) -->
보통 원자의 그림을 상상하면 태양계를 떠올립니다.
- 중심의 원자핵
- 타원 레일을 따라 공전하는 전자

그러나 여기엔 역설이 있습니다:
- 전자는 방향을 꺾으며 원운동을 할 때 에너지를 잃으며 빛을 뿜어냅니다 <v:term label="라모르 복사" tone="amber">\`P = q²a² / 6πε₀c³\`</v:term>
- 에너지를 잃은 전자는 <v:em tone="danger">원자핵과 충돌하게 됩니다</v:em>.

<v:deep summary="고전 전자기학 붕괴 계산" badge="τ ≈ 1.6×10⁻¹¹ s" tone="amber">
  \`P = q²a² / 6πε₀c³\`, \`τ ≈ 1.6×10⁻¹¹ s\`
</v:deep>`
  };

  function ok(data) {
    return { ok: true, data: data, meta: META };
  }

  global.WsOrbitalV2Api = {
    getBenchmark: function () { return ok(BENCHMARK); },
    getArticle: function () { return ok(ARTICLE); },
    getTerms: function () { return ok(TERMS); },
    getDeeps: function () { return ok(DEEPS); },
    getMermaidFlow: function () { return ok(MERMAID_FLOW); },
    getCompareCards: function () { return ok(COMPARE_CARDS); },
    getOrbitals: function () { return ok(ORBITALS); },
    getDslSnippet: function (viewMode) {
      return ok({ viewMode: viewMode, source: DSL_SNIPPETS[viewMode] || DSL_SNIPPETS.synthesis });
    }
  };
})(window);
