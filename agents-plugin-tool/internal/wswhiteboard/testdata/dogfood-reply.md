<ws:wref topic="ws-view-showcase"/>에 3탭 풀 스펙 쇼케이스(인터랙티브 Mermaid·7종 톤·팝오버·드로어·시퀀스)를 띄웠고, 아래는 방금 머지된 일반 채팅 버블 라이브 `<ws:view>` 쇼케이스입니다 (`ws-view` 컨벤션·프롬프트 보강도 병렬 착수 완료).

<ws:view state="tab=summary;pick=chat;open=">
  <v:tabs state="tab">
    <v:tab value="summary" label="채팅 라이브 카드">
      <v:stack>
        <v:row align="between">
          <v:badge tone="green" dot>LIVE · 4b85f15c5</v:badge>
          <v:badge tone="purple">261201-feat-ws-chat-view-dsl</v:badge>
        </v:row>
        <v:grid cols="2">
          <v:card title="일반/컴패니언 채팅" subtitle="클릭해 상세 보기" badge="NEW" badge-tone="amber" tone="amber" ws-set="pick=chat" active-when="pick == chat">
            <v:kv k="렌더" v="div.doc-frame (iframe)" mono/>
          </v:card>
          <v:card title="화이트보드 패널" subtitle="클릭해 상세 보기" badge="Board" badge-tone="blue" tone="blue" ws-set="pick=board" active-when="pick == board">
            <v:kv k="래퍼" v="&lt;wb:raw&gt; + text/ws-view" mono/>
          </v:card>
        </v:grid>
        <v:when expr="pick == chat">
          <v:callout title="채팅 버블 경로 (신규)" tone="amber">
            완료 응답의 줄 시작 <code>&lt;ws:view&gt;</code>를 서버에서 sanitize한 뒤 샌드박스 iframe으로 격리하고 <code>ResizeObserver</code>로 높이를 자동 동기화합니다.
          </v:callout>
        </v:when>
        <v:when expr="pick == board">
          <v:callout title="화이트보드 패널 경로" tone="blue">
            <code>&lt;wb:panel&gt;&lt;wb:raw&gt;</code> 안에 작성하면 넓은 화면에서 사이드 시트와 비트 레일이 자동으로 펼쳐집니다.
          </v:callout>
        </v:when>
        <v:trigger ws-toggle="open=tones" active-when="open == tones">허용 tone 7종 확인 (드로어 열기)</v:trigger>
        <v:drawer when="open == tones" title="ws-view.js 허용 tone 전체">
          <v:row>
            <v:badge tone="default">default</v:badge>
            <v:badge tone="blue">blue</v:badge>
            <v:badge tone="green">green</v:badge>
            <v:badge tone="amber">amber</v:badge>
            <v:badge tone="purple">purple</v:badge>
            <v:badge tone="red">red</v:badge>
            <v:badge tone="muted">muted</v:badge>
          </v:row>
        </v:drawer>
      </v:stack>
    </v:tab>
    <v:tab value="flow" label="미니 다이어그램">
      <v:mermaid title="채팅 &lt;ws:view&gt; 미니 흐름" height="280">
        flowchart LR
          A[채팅 응답] --> B[Sanitize]
          B --> C[doc-frame]
          C --> D[ws-view.js]
        <v:node for="A" title="완료 응답" summary="줄 시작 &lt;ws:view&gt;" tone="purple"/>
        <v:node for="B" title="HTML 정화" summary="script/iframe 제거" tone="amber"/>
        <v:node for="C" title="Lazy iframe" summary="높이 자동 동기화" tone="blue"/>
        <v:node for="D" title="선언형 뷰" summary="무-JS 상태 전환" tone="green"/>
        <v:beat title="1. 안전 격리" focus="A,B,C" tone="amber">서버가 authored HTML을 정화한 뒤 샌드박스 프레임에 담습니다.</v:beat>
        <v:beat title="2. 즉시 인터랙션" focus="C,D" tone="green">클릭·탭·드로어가 스크립트 없이 즉시 동작합니다.</v:beat>
      </v:mermaid>
    </v:tab>
  </v:tabs>
</ws:view>