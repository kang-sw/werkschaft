(function () {
  var cases = [
    ['케이스 1 · 긴 마크다운 패널 중간 섹션 수정', '바뀐 곳은 "3. 롤아웃 단계"인데, 현재 방식은 머리말만 보입니다.'],
    ['케이스 2 · 표의 특정 행 갱신', '행 하나가 추가되고 하나가 완료로 바뀌었습니다.'],
    ['케이스 3 · <ws:view> 대시보드 부분 갱신 (답글과 짝지은 카드)', '탭 안의 지표 두 개와 판정 callout이 바뀌었습니다.'],
    ['케이스 4 · 차트와 아래쪽 항목의 분산 수정', '차트 데이터와 후속 후보 항목 2개가 바뀌었습니다.']
  ];
  var names = { base: '현재 방식 (상단 고정)', a: '안 1 · 위치 키커 + 변경 본문', b: '안 2 · 구조 특화 요약' };
  var chat = [
    ['롤아웃 조건을 조금 더 보수적으로 잡아 주세요.', '3장의 승격 조건을 고치고 제약을 하나 더했습니다.'],
    ['검증 표도 지금 상태로 맞춰 주세요.', 'wsl-build 디스크 가드를 행으로 넣고 M32 스윕은 완료로 바꿨습니다.'],
    ['메모리가 아직도 계속 늘어나나요?', null],
    ['다음에 손볼 후보도 정리해 주세요.', '차트를 새 측정값으로 바꾸고 Track D 후보를 다시 적었습니다.']
  ];

  function el(tag, cls, text) {
    var node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text) node.textContent = text;
    return node;
  }
  function clone(id) { return document.getElementById(id).content.cloneNode(true); }
  function card(n, option) {
    var shell = clone('s' + n);
    shell.querySelector('.wbupdate-panel-body').appendChild(clone('b' + n + '-' + option));
    return shell;
  }

  var compare = document.getElementById('view-compare');
  cases.forEach(function (c, i) {
    var section = el('section', 'case');
    var cols = el('div', 'cols');
    section.append(el('h2', '', c[0]), el('p', '', c[1]), cols);
    Object.keys(names).forEach(function (key) {
      var col = el('div');
      col.append(el('div', 'colname', names[key]), card(i + 1, key));
      cols.appendChild(col);
    });
    compare.appendChild(section);
  });
  ['a', 'b'].forEach(function (option) {
    var stream = document.getElementById('view-' + option);
    chat.forEach(function (turn, i) {
      stream.appendChild(el('div', 'say user', turn[0]));
      stream.appendChild(card(i + 1, option));
      if (turn[1]) stream.appendChild(el('div', 'say', turn[1]));
    });
  });
  document.getElementById('fallback').appendChild(clone('fb'));

  document.querySelectorAll('[data-view]').forEach(function (button) {
    button.addEventListener('click', function () {
      document.querySelectorAll('[data-view]').forEach(function (other) {
        var on = other === button;
        other.setAttribute('aria-pressed', String(on));
        document.getElementById('view-' + other.dataset.view).hidden = !on;
      });
      window.scrollTo(0, 0);
    });
  });
  function toggle(id, cls, classWhenPressed) {
    var button = document.getElementById(id);
    button.addEventListener('click', function () {
      var on = button.getAttribute('aria-pressed') !== 'true';
      button.setAttribute('aria-pressed', String(on));
      document.body.classList.toggle(cls, on === classWhenPressed);
    });
  }
  toggle('clamp', 'unclamped', false);
  toggle('hover', 'hovering', true);
})();
