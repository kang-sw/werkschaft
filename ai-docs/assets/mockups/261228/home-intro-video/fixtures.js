/* Fixture storage. Only mock-api.js reads this. The manifest shape models the
 * future shared JSON video manifest used by both the site and the app:
 * manifest/poster/captions are daemon-proxied, the MP4 lives on a media tag. */
(function () {
  'use strict';
  function variant(dub, sec, tag, subs) {
    return {
      durationSec: sec,
      poster: './assets/werkschaft-tour-' + dub + '.jpg',
      media: { releaseTag: tag, file: 'werkschaft-tour-' + dub + '.mp4', type: 'video/mp4' },
      captions: subs
    };
  }
  window.FIX_MANIFEST = {
    schemaVersion: 1,
    videos: [
      {
        id: 'product-tour', sample: false, title: '제품 투어', summary: 'Werkschaft가 컨텍스트와 에이전트를 다루는 방식',
        variants: {
          ko: variant('ko', 325, 'v0.57.2', ['ko', 'en']),
          en: variant('en', 300, 'v0.57.1', ['en', 'ko', 'ja', 'zh-Hans']),
          ja: variant('ja', 375, 'v0.57.1', ['ja', 'en']),
          'zh-Hans': variant('zh-Hans', 322, 'v0.57.1', ['zh-Hans', 'en'])
        }
      },
      { id: 'sample-advanced', sample: true, title: '고급 사용자 워크플로 투어', summary: '티어 라우팅 · 워크트리 · 리뷰 게이트', tone: 'a', durationSec: 492, variants: {} },
      { id: 'sample-rig', sample: true, title: '컴패니언·리깅 스튜디오 퀵스타트', summary: 'VRM 팩 가져오기와 동작 확인', tone: 'b', durationSec: 208, variants: {} }
    ]
  };
  /* Stand-in lines for locales with no authored track yet (badged as sample). */
  window.FIX_SAMPLE_LINES = {
    en: ['Sample caption for a future video.', 'Each card gets its own chapters.'],
    ko: ['향후 영상용 샘플 자막입니다.', '카드마다 자체 챕터를 가집니다.'],
    ja: ['今後の動画向けのサンプル字幕です。', 'カードごとにチャプターがあります。'],
    'zh-Hans': ['这是未来视频的示例字幕。', '每张卡片都有自己的章节。'],
    'zh-Hant': ['AI 模型根據目前為止的內容，\n一次只預測一個詞元。', '詞元，詞元，還是詞元。', '每一次，有用的回答、', '失敗的工具呼叫、閒聊，', '全都成為下一個詞元的輸入。', '輸入一長，就有兩個問題。'],
    es: ['A partir de todo lo anterior,\nel modelo predice un solo token.', 'Token. Token. Otra vez.', 'Cada vez, las respuestas útiles,', 'las llamadas fallidas, la charla,', 'todo alimenta el siguiente token.', 'Una entrada larga cuesta el doble.'],
    fr: ['À partir de tout ce qui précède,\nle modèle prédit un seul token.', 'Token. Token. Encore.', 'À chaque fois, les réponses utiles,', 'les appels ratés, les bavardages,', 'tout nourrit le token suivant.', 'Une longue entrée coûte deux fois.'],
    de: ['Aus allem bisher Gesagten\nsagt das Modell ein Token voraus.', 'Token. Token. Wieder.', 'Jedes Mal werden gute Antworten,', 'fehlgeschlagene Aufrufe, Geplauder', 'zur Eingabe fürs nächste Token.', 'Lange Eingaben kosten doppelt.'],
    'pt-BR': ['Com tudo o que veio antes,\no modelo prevê um único token.', 'Token. Token. De novo.', 'A cada vez, respostas úteis,', 'chamadas com falha, conversa fiada,', 'tudo alimenta o próximo token.', 'Entradas longas custam em dobro.'],
    ru: ['По всему, что было до этого,\nмодель предсказывает один токен.', 'Токен. Токен. Снова.', 'Каждый раз полезные ответы,', 'неудачные вызовы и болтовня —', 'всё идёт на вход следующего токена.', 'Длинный ввод обходится вдвойне.'],
    it: ['Da tutto ciò che precede,\nil modello prevede un solo token.', 'Token. Token. Ancora.', 'Ogni volta, risposte utili,', 'chiamate fallite, chiacchiere,', 'tutto alimenta il token successivo.', 'Un input lungo costa doppio.']
  };
  window.FIX_RELEASE_NOTES = [
    ['새 기능', '새 소식 배치 확인용 예시 항목입니다.'],
    ['개선', '실제 노트 내용은 이 목업의 범위가 아닙니다.'],
    ['수정', '272px 슬롯의 폭과 높이를 보여 줍니다.']
  ];
})();
