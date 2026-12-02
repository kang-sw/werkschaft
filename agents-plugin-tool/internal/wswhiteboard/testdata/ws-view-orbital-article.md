<ws:view>
  <v:article eyebrow="WS:VIEW v2 SYNTHESIS · DYSLEXIA-FRIENDLY EDITORIAL" title="전자의 오비탈 운동 — 행성 궤도가 아니라 '확률의 구름'인 이유" subtitle="장황한 비유 대신 핵심 원리를 간결한 개조식으로 읽고, 필요한 수식만 호버 칩과 심화 레일로 즉시 확인합니다." depth-lock="true">
    <v:beat id="beat-1" num="01" title="태양계 모형의 치명적 역설">
      <v:lead>보통 원자의 그림을 상상하면 태양계를 떠올립니다.</v:lead>

      - 중심의 원자핵
      - 타원 레일을 따라 공전하는 전자

      <v:lead>그러나 여기엔 역설이 있습니다:</v:lead>

      - 전자는 방향을 꺾으며 원운동을 할 때 에너지를 잃으며 빛을 뿜어냅니다 <v:term label="라모르 복사" tag="P ∝ a²" tone="amber" title="라모르 복사 (Larmor Radiation)" formula="P = \frac{q^2 a^2}{6\pi\varepsilon_0 c^3},\quad \tau \approx 1.6\times 10^{-11}\,\mathrm{s}">가속하는 전하가 전자기파 형태로 에너지를 연속 방출하는 고전 전자기학 법칙.<svg viewBox="0 0 110 70" aria-hidden="true"><circle cx="55" cy="35" r="26" fill="none" stroke="rgba(154,162,178,0.28)" stroke-dasharray="3 3"/><path d="M 81 35 C 81 51 66 59 51 56 C 36 53 31 40 36 27 C 41 17 53 15 62 21 C 69 27 67 38 59 40 C 54 41 52 36 55 35" fill="none" stroke="#f0797e" stroke-width="1.8" stroke-linecap="round"/><circle cx="55" cy="35" r="3.8" fill="#e0a84a"/><circle cx="81" cy="35" r="3" fill="#5b9bf0"/><text x="5" y="13" fill="#e0a84a" font-size="8" font-family="monospace">τ≈10<tspan dy="-3" font-size="6">-11</tspan><tspan dy="3">s</tspan></text></svg></v:term>
      - 에너지를 잃은 전자는 <v:em tone="danger">원자핵과 충돌하게 됩니다</v:em>.

      <v:deep summary="고전 전자기학 붕괴 계산 — 라모어 복사 출력과 수명" badge="τ ≈ 1.6×10⁻¹¹ s" tone="amber">
        $$
        P = \frac{q^2 a^2}{6\pi\varepsilon_0 c^3},\qquad \tau_{\mathrm{collapse}} \approx 1.6\times 10^{-11}\,\mathrm{s}
        $$

        - 보어 반지름 r ≈ 0.529 Å에서 구심가속도는 a ≈ 9.0 × 10²² m/s²에 도달합니다.
        - 복사 출력 P ∝ a²이므로 연속 궤도 모델에서는 에너지가 10⁻¹¹초 내에 고갈됩니다.

        <v:kv k="구심 가속도 a" v="9.0 × 10²² m/s²" mono />
        <v:kv k="고전 붕괴 수명 τ" v="1.6 × 10⁻¹¹ s" mono tone="amber" />
        <v:kv k="결론" v="연속 원궤도 안정해 부재" tone="red" />
      </v:deep>

      <v:mermaid title="왜 고전 궤도는 무너지고 양자 정상파는 버티는가?">
        flowchart LR
          subgraph classical ["고전 전자기학 경로 (실패)"]
            c1["원운동 (가속 전하)"] --> c2["라모르 복사 손실"] --> c3["10⁻¹¹초 내 핵 붕괴"]
          end
          subgraph quantum ["양자 정상파 경로 (실재)"]
            q1["전자 파동 (2πr = nλ)"] --> q2["정상파 경계 조건"] --> q3["안정 오비탈 구름"]
          end
        <v:node for="c1" title="원운동 (가속 전하)" badge="고전 전제" summary="방향 전환 = 지속적 구심가속" tone="amber">속력이 일정해도 속도 벡터가 매 순간 꺾이므로, 고전 전자기학에서는 강한 가속 운동입니다.</v:node>
        <v:node for="c2" title="라모르 복사 손실" badge="P ∝ a²" summary="전자기파 방출로 에너지 유출" tone="amber">가속하는 전하는 빛을 뿜으며 궤도 에너지를 잃고 반지름이 계속 줄어듭니다.</v:node>
        <v:node for="c3" title="10⁻¹¹초 내 핵 붕괴" badge="모순 발생" summary="나선 추락 → 안정된 원자 불가" tone="red">수소 원자는 약 1.6×10⁻¹¹초 만에 붕괴해야 하므로, 현실의 안정된 물질을 설명하지 못합니다.</v:node>
        <v:node for="q1" title="전자 파동 (2πr = nλ)" badge="양자 전환" summary="입자 궤도 대신 닫힌 파동" tone="blue">전자를 핵 둘레를 감싸는 물질파로 보면, 정수 배 파장이 들어맞는 상태만 보강 간섭으로 남습니다.</v:node>
        <v:node for="q2" title="정상파 경계 조건" badge="Ĥψ = Eψ" summary="이산 에너지 Eₙ · 시간 불변 밀도" tone="purple">허용된 고유 상태에서는 |ψ|²가 시간에 무관하므로 복사 에너지 손실이 0이 됩니다.</v:node>
        <v:node for="q3" title="안정 오비탈 구름" badge="물리적 실재" summary="1s · 2p · 3d 확률 분포 유지" tone="green">바닥 상태(n=1) 이하로 내려갈 정상파가 없어 원자는 영구적으로 안정 상태를 유지합니다.</v:node>
        <v:scene label="전체 비교" focus="c1,c2,c3,q1,q2,q3" />
        <v:scene label="고전 붕괴 경로" focus="c1,c2,c3" />
        <v:scene label="양자 정상파 해법" focus="q1,q2,q3" />
      </v:mermaid>
    </v:beat>

    <v:beat id="beat-2" num="02" title="원자가 무너지지 않는 이유 — 닫힌 정상파와 확률 구름">
      <v:lead>핵으로 추락하지 않는 해답은 전자를 입자가 아닌 파동으로 보는 데 있습니다:</v:lead>

      - 핵 둘레를 한 바퀴 감았을 때 마루와 골이 딱 맞물리는 <v:em tone="accent">정상파 패턴</v:em>만 살아남습니다 <v:term label="드브로이 정상파" tag="2πr = nλ" tone="blue" title="드브로이 정상파 조건 (Standing Wave)" formula="2\pi r = n\lambda,\qquad \lambda = \frac{h}{p}">핵 둘레에 정수 배 파장이 들어맞을 때만 보강 간섭으로 유지되는 안정 파동 상태.<svg viewBox="0 0 110 70" aria-hidden="true"><circle cx="55" cy="35" r="21" fill="none" stroke="rgba(154,162,178,0.25)" stroke-dasharray="2 3"/><path d="M 79 35 Q 76 50 65 56 Q 54 61 43 55 Q 32 49 31 35 Q 32 21 43 15 Q 54 9 65 14 Q 76 20 79 35 Z" fill="rgba(91,155,240,0.11)" stroke="#5b9bf0" stroke-width="1.8"/><circle cx="55" cy="35" r="3.2" fill="#e0a84a"/><text x="6" y="12" fill="#5b9bf0" font-size="8" font-family="monospace">2πr = nλ</text></svg></v:term>
      - 이 상태에서는 전하 분포가 시간에 따라 변하지 않아 에너지를 잃지 않습니다
      - 우리가 그릴 수 있는 것은 궤도(선)가 아니라 발견 가능성이 퍼진 <v:em tone="ok">3차원 확률 구름</v:em>입니다 <v:term label="확률 밀도 |ψ|²" tag="Born 규칙" tone="purple" title="보른 확률 밀도 (Born Rule)" formula="P(r,\theta,\phi)\,dV = |\psi|^2\,dV">파동함수 ψ의 절댓값 제곱 |ψ|²이 특정 미소 공간에서 전자를 발견할 확률을 결정.<svg viewBox="0 0 110 70" aria-hidden="true"><line x1="10" y1="54" x2="100" y2="54" stroke="rgba(154,162,178,0.35)" stroke-width="1"/><path d="M 12 54 C 28 54 36 14 55 14 C 74 14 82 54 98 54 Z" fill="rgba(165,123,240,0.24)" stroke="#a57bf0" stroke-width="1.8"/><text x="46" y="11" fill="#a57bf0" font-size="8.5" font-family="monospace">|ψ|²</text><text x="33" y="65" fill="#9aa2b2" font-size="7.5" font-family="sans-serif">90% 발견 영역</text></svg></v:term>

      <v:deep summary="시간 독립 슈뢰딩거 방정식과 보른 확률 정규화" badge="Ĥψ = Eψ · |ψ|²" tone="blue">
        $$
        \left[-\frac{\hbar^2}{2m}\nabla^2 - \frac{e^2}{4\pi\varepsilon_0 r}\right]\psi = E\psi,\qquad \int_{\mathrm{all}} |\psi|^2\,dV = 1
        $$

        - 쿨롱 퍼텐셜 하에서 단일값·유한 경계 조건을 부과하면 이산 고유 에너지 Eₙ = −13.6/n² eV만 허용됩니다.
        - 정상 상태(stationary state)의 시간 인자 e^(−iEt/ℏ)는 |ψ|²에서 소거되므로 전하 밀도가 시간에 무관하며 복사가 일어나지 않습니다.

        <v:kv k="변수 분리" v="ψₙₗₘ(r,θ,φ) = Rₙₗ(r)·Yₗᵐ(θ,φ)" mono tone="purple" />
        <v:kv k="고유 에너지 Eₙ" v="−13.6 / n² eV" mono tone="blue" />
        <v:kv k="오비탈 등치면" v="누적 발견 확률 90% 경계" tone="green" />
      </v:deep>

      <v:compare cols="1:1">
        <v:card title="보어 궤도" badge="오해" tone="amber">
          - 전자를 점 구슬로 보고 원형 선로 위를 공전시킴
          - 가속 복사(10⁻¹¹초 붕괴)를 별도 금지 규칙으로 덮음
          - 매 순간 위치와 속도가 확정된 궤적을 가정
          - 2p 아령·3d 도넛 같은 화학 결합 방향을 설명 불가
        </v:card>
        <v:card title="오비탈 구름" badge="실제" tone="blue">
          - 전자를 핵 주위 정상파 ψ(r,θ,φ)로 기술
          - 정상 상태는 |ψ|²가 시간 불변이라 복사 붕괴 없음
          - Δx·Δp ≥ ℏ/2에 따라 공간 확률 밀도 자체가 실재
          - 마디면(n−1개)과 위상 부호가 분자 기하학을 예측
        </v:card>
      </v:compare>
    </v:beat>

    <v:beat id="beat-3" num="03" title="1s → 2p → 3d, 모양을 조각하는 마디면">
      <v:lead>오비탈이 공에서 아령·도넛으로 분화되는 기준은 단 두 가지입니다:</v:lead>

      - 에너지가 높아질수록 발견 확률이 정확히 0인 <v:em tone="warn">마디면(Node)</v:em>이 하나씩 늘어납니다 <v:term label="마디면 Node" tag="|ψ|² = 0" tone="amber" title="마디면 (Nodal Surface)" formula="N_{\mathrm{total}} = n-1\quad (\ell\;\text{각마디} + n-\ell-1\;\text{지름})">파동의 위상이 +에서 −로 반전되며 전자 발견 확률이 정확히 0이 되는 경계면.<svg viewBox="0 0 110 70" aria-hidden="true"><ellipse cx="55" cy="19" rx="15" ry="12" fill="rgba(91,155,240,0.26)" stroke="#5b9bf0" stroke-width="1.3"/><ellipse cx="55" cy="51" rx="15" ry="12" fill="rgba(165,123,240,0.26)" stroke="#a57bf0" stroke-width="1.3"/><line x1="12" y1="35" x2="98" y2="35" stroke="#e0a84a" stroke-width="1.6" stroke-dasharray="4 3"/><text x="72" y="31" fill="#e0a84a" font-size="7.5" font-family="monospace">Node=0</text><text x="52" y="22" fill="#e6e8ee" font-size="9" font-family="monospace">+</text><text x="52" y="54" fill="#e6e8ee" font-size="9" font-family="monospace">−</text></svg></v:term>
      - 세 정수 좌표가 오비탈의 크기·모양·공간 방향을 완전히 결정합니다 <v:term label="양자수 (n,l,mₗ)" tag="정수 좌표" tone="green" title="양자수 삼중항 (n, l, mₗ)" formula="n \ge 1,\quad 0 \le \ell \le n-1,\quad |m_{\ell}| \le \ell">주양자수 n(크기·에너지), 방위 l(모양), 자기 mₗ(공간 배향)이 오비탈을 유일 결정.<svg viewBox="0 0 110 70" aria-hidden="true"><rect x="8" y="10" width="28" height="22" rx="5" fill="rgba(91,155,240,0.16)" stroke="#5b9bf0"/><rect x="41" y="10" width="28" height="22" rx="5" fill="rgba(165,123,240,0.16)" stroke="#a57bf0"/><rect x="74" y="10" width="28" height="22" rx="5" fill="rgba(92,196,106,0.16)" stroke="#5cc46a"/><text x="19" y="25" fill="#e6e8ee" font-size="10" font-family="monospace">n</text><text x="52" y="25" fill="#e6e8ee" font-size="10" font-family="monospace">l</text><text x="82" y="25" fill="#e6e8ee" font-size="10" font-family="monospace">mₗ</text><text x="14" y="48" fill="#9aa2b2" font-size="8" font-family="sans-serif">크기</text><text x="47" y="48" fill="#9aa2b2" font-size="8" font-family="sans-serif">모양</text><text x="80" y="48" fill="#9aa2b2" font-size="8" font-family="sans-serif">방향</text></svg></v:term>
      - 1s(마디 0 · 구형) → 2p_z(마디 1 · 아령형) → 3d_z²(마디 2 · 쌍극+도넛)로 모양이 갈라집니다

      <v:deep summary="양자수 (n, l, mₗ) 제약과 각·지름 마디면 공식" badge="N = n − 1" tone="purple">
        $$
        N_{\mathrm{total}} = n-1\qquad |\qquad N_{\mathrm{angular}} = \ell,\quad N_{\mathrm{radial}} = n-\ell-1
        $$

        - 구면조화함수 Yₗᵐ(θ,φ)의 영점 집합이 각마디면(평면·원뿔)을 만들고, 양쪽에서 ψ의 위상 부호(+, −)가 뒤집힙니다.
        - 마디 수가 늘어날수록 파동 곡률(|∇ψ|²)이 커져 운동 에너지가 단계적으로 상승합니다.

        <v:kv k="1s · (1, 0, 0)" v="마디 0 (구형 대칭)" mono tone="blue" />
        <v:kv k="2p_z · (2, 1, 0)" v="각마디 1 (z = 0 평면)" mono tone="amber" />
        <v:kv k="3d_z² · (3, 2, 0)" v="각마디 2 (θ = 54.7°, 125.3° 원뿔)" mono tone="purple" />
      </v:deep>

      <v:figure title="전자 오비탈 확률 구름 시뮬레이터" tone="blue" caption="z = 0 마디면에서 발견 확률이 정확히 0이 되며, 구름이 위(+)와 아래(−) 두 로브로 나뉩니다.">
        <svg viewBox="0 0 660 240" width="100%" role="img">
          <g transform="translate(110 115)">
            <circle r="67" fill="rgba(91,155,240,0.08)"/>
            <circle r="55" fill="rgba(91,155,240,0.12)"/>
            <circle r="42" fill="rgba(91,155,240,0.18)"/>
            <circle r="28" fill="rgba(91,155,240,0.24)"/>
            <ellipse rx="67" ry="20" fill="none" stroke="#5b9bf0" stroke-opacity="0.45"/>
            <ellipse rx="20" ry="67" fill="none" stroke="#5b9bf0" stroke-opacity="0.45"/>
            <circle r="4" fill="#e0a84a"/>
            <text x="0" y="-90" text-anchor="middle" fill="#5b9bf0" font-size="15" font-family="monospace">1s (구형)</text>
            <text x="0" y="90" text-anchor="middle" fill="#9aa2b2" font-size="12">마디면 0개 · −13.60 eV</text>
          </g>
          <g transform="translate(330 115)">
            <ellipse cy="-38" rx="29" ry="41" fill="rgba(91,155,240,0.26)" stroke="#5b9bf0" stroke-width="1.4"/>
            <ellipse cy="38" rx="29" ry="41" fill="rgba(165,123,240,0.26)" stroke="#a57bf0" stroke-width="1.4"/>
            <ellipse rx="74" ry="12" fill="rgba(224,168,74,0.10)" stroke="#e0a84a" stroke-width="1.4" stroke-dasharray="4 3"/>
            <circle r="4" fill="#e0a84a"/>
            <text x="0" y="-34" text-anchor="middle" fill="#5b9bf0" font-size="19">+</text>
            <text x="0" y="44" text-anchor="middle" fill="#a57bf0" font-size="19">−</text>
            <text x="45" y="-15" fill="#e0a84a" font-size="11" font-family="monospace">z = 0</text>
            <text x="0" y="-90" text-anchor="middle" fill="#5b9bf0" font-size="15" font-family="monospace">2p_z (아령형 + 마디면)</text>
            <text x="0" y="90" text-anchor="middle" fill="#9aa2b2" font-size="12">각마디면 1개 · −3.40 eV</text>
          </g>
          <g transform="translate(550 115)">
            <ellipse cy="-43" rx="24" ry="37" fill="rgba(91,155,240,0.26)" stroke="#5b9bf0" stroke-width="1.4"/>
            <ellipse cy="43" rx="24" ry="37" fill="rgba(91,155,240,0.26)" stroke="#5b9bf0" stroke-width="1.4"/>
            <ellipse rx="63" ry="19" fill="none" stroke="#a57bf0" stroke-width="14" stroke-opacity="0.5"/>
            <ellipse rx="63" ry="19" fill="none" stroke="#a57bf0" stroke-width="1.3"/>
            <path d="M -70 -49 L 0 0 L 70 -49 M -70 49 L 0 0 L 70 49" fill="none" stroke="#e0a84a" stroke-width="1.2" stroke-dasharray="4 3"/>
            <circle r="4" fill="#e0a84a"/>
            <text x="0" y="-39" text-anchor="middle" fill="#5b9bf0" font-size="19">+</text>
            <text x="0" y="49" text-anchor="middle" fill="#5b9bf0" font-size="19">+</text>
            <text x="57" y="6" text-anchor="middle" fill="#a57bf0" font-size="19">−</text>
            <text x="0" y="-90" text-anchor="middle" fill="#a57bf0" font-size="15" font-family="monospace">3d_z² (도넛 + 쌍극)</text>
            <text x="0" y="90" text-anchor="middle" fill="#9aa2b2" font-size="12">각마디면 2개 · −1.51 eV</text>
          </g>
          <text x="330" y="231" text-anchor="middle" fill="#e0a84a" font-size="11">마디면: |ψ|² = 0 · 위상 + / −</text>
        </svg>
        <v:kv k="1s · (1, 0, 0)" v="구형 대칭 (Spherical) · 마디면 0개 · 원점 제외 전 공간 |ψ|² &gt; 0" tone="blue" />
        <v:kv k="2p_z · (2, 1, 0)" v="아령형 쌍극 (Dumbbell) · 각마디면 1개 · 적도 평면 z = 0 (위 + / 아래 − 반전)" tone="amber" />
        <v:kv k="3d_z² · (3, 2, 0)" v="쌍극 로브 + 적도 도넛 링 · 각마디면 2개 · 원뿔면 θ = 54.7° / 125.3° (3cos²θ − 1 = 0)" tone="purple" />
      </v:figure>
    </v:beat>

    <v:beat id="beat-4" num="04" title="궤적을 못 그리는 건 현미경 탓이 아니다">
      <v:lead>확률 구름은 "몰라서 흐리게 그린 그림"이 아닙니다:</v:lead>

      - 위치를 원자 크기 안으로 좁히면 운동량의 폭이 필연적으로 넓어집니다 <v:term label="불확정성 원리" tag="Δx·Δp ≥ ℏ/2" tone="blue" title="하이젠베르크 불확정성 원리" formula="\Delta x\cdot\Delta p \ge \frac{\hbar}{2}">위치와 운동량은 동시에 날카로운 값을 가질 수 없어 고전적 궤적 자체가 정의 불가.<svg viewBox="0 0 110 70" aria-hidden="true"><path d="M 8 50 Q 23 50 31 20 Q 39 50 53 50" fill="none" stroke="#5b9bf0" stroke-width="1.7"/><path d="M 57 42 Q 68 24 79 42 Q 90 56 102 36" fill="none" stroke="#5cc46a" stroke-width="1.7"/><text x="14" y="14" fill="#5b9bf0" font-size="7.8" font-family="monospace">좁은 Δx</text><text x="64" y="14" fill="#5cc46a" font-size="7.8" font-family="monospace">넓은 Δp</text><text x="23" y="64" fill="#9aa2b2" font-size="7.8" font-family="monospace">Δx·Δp ≥ ℏ/2</text></svg></v:term>
      - 전자의 경로가 숨겨진 것이 아니라 <v:em tone="accent">고전적 '궤적' 개념 자체가 존재하지 않습니다</v:em>

      <v:deep summary="비교환 연산자 [x̂, p̂] = iℏ와 궤적 비존재 증명" badge="Δx·Δp ≥ ℏ/2" tone="green">
        $$
        [\hat{x},\hat{p}] = i\hbar\qquad \Rightarrow\qquad \Delta x\cdot\Delta p \ge \frac{\hbar}{2}
        $$

        - Δx ~ a₀(5.3×10⁻¹¹ m)로 국한하면 최소 운동량 폭 Δp ≥ 1.0×10⁻²⁴ kg·m/s가 강제되어 원자 반경 수준의 퍼짐이 불가피합니다.
        - 위치와 운동량의 공통 고유상태가 존재하지 않으므로, 고전적 궤적 (x(t), p(t))는 측정 오차가 아니라 수학적·물리적 비존재입니다.

        <v:kv k="교환자" v="[x̂, p̂] = iℏ ≠ 0" mono tone="purple" />
        <v:kv k="하한 상수 ℏ/2" v="5.27 × 10⁻³⁵ J·s" mono />
        <v:kv k="핵심 해석" v="관측 한계가 아닌 궤적의 비존재" tone="green" />
      </v:deep>

      <v:callout title="한 줄 정리 (&lt;v:callout&gt;)" tone="green">
        원자 속 전자는 선로를 도는 구슬이 아니라, 정상파 경계 조건과 마디면이 조각한 3차원 확률 구름으로 존재합니다.
      </v:callout>
    </v:beat>
  </v:article>
</ws:view>
