# Werkschaft — Voiceover Script v2

**English voice · en-GB · 135 words per minute · Korean closed captions**

A British systems engineer in his late forties or fifties, talking to colleagues. Use the measured cadence of a BBC science documentary. Stay conversational, with enough space to think between phrases. Give the extraordinary model and its ability to print “OK” exactly the same respect.

Read across cue boundaries as one monologue. Explain what a choice costs, what it preserves or who has to make it. Leave the action to the pictures. Skip sales language, theatrical accents and knowing winks. The Korean column carries the same thought at subtitle length.

## Timing for the first read

The 76 cues run **263.25 s** on the preview clock. The 675 English words take **300.00 s** at 135 wpm, or about **302.22 s** with names and figures expanded. Act 2 holds from step 40 are provisional: each phrase owns its own step, so the recorded take sets the final step boundaries.

| Chapter | EN words | Hold (s) | At 135 wpm (s) | Read aloud (s) | Read − hold (s) |
|:--|--:|--:|--:|--:|--:|
| 1-1 | 67 | 25.35 | 29.78 | 29.78 | +4.43 |
| 1-2 | 31 | 10.50 | 13.78 | 13.78 | +3.28 |
| 1-3 | 114 | 42.40 | 50.67 | 50.67 | +8.27 |
| 2-1 | 83 | 43.40 | 36.89 | 36.89 | −6.51 |
| 2-2 | 55 | 21.00 | 24.44 | 24.44 | +3.44 |
| 2-3 | 172 | 56.80 | 76.44 | 76.44 | +19.64 |
| 2-4 | 83 | 29.60 | 36.89 | 39.11 | +9.51 |
| 2-5 | 70 | 34.20 | 31.11 | 31.11 | −3.09 |
| **Total** | 675 | 263.25 | 300.00 | 302.22 | +38.97 |

Words are counted by whitespace. The JSON sums each cue’s estimate rounded to the nearest millisecond. Read-aloud estimates expand “xlarge”, “82.7” and “95.3%” as directed below. Both estimates exclude pauses. A positive difference means the voice may overrun the chapter.

**Sync priorities**

- Record 0–8 as one take. Place the four short cues on their original 750, 700, 700 and 700 ms beats. If necessary, give step 0 a longer lead-in.
- Carry the input comparison from 11 into 12. Keep the same dry tone across 24–25 and stress the saving at 33.
- Keep 19–21 brisk. Preserve the continuous rhythm through 35–37.
- Read 40–43 as one sentence, 44–45 as one sentence, 56–57 across the ellipsis and 66–69 as one list. Cut the step boundaries at the measured phrase onsets.
- At 65 let the two figures span the 35-day measurement window.
- At 72 the thirteen words of the request land on `voiceSync.words[].atMs`, in milliseconds from cue entry, straight after the typed `/lead-tune `. The offsets are provisional. Replace them with measured word onsets from the recorded take, without stretching the audio; the Refining… beat, the send and the reply card follow the last word.
- Use the local step numbers from the manifest. The first three chapters share one scene, so their local numbers run from 0 to 33. The JSON copies visual settle times from `motion.settleMs` by global step.

## 1-1 · What goes into the next token

Give the opening clause and the input price room at 0 and 11. Keep 1–4 on their original beats.

| Step | Chapter:local | Hold (ms) | English voice | 한국어 자막 | Delivery |
|---:|:---|---:|:---|:---|:---|
| 0 | 1-1:0 | 1800 | From everything so far, the model predicts | AI 모델이 지금까지의 내용으로 예측하는 건 | Carry the thought straight into the first beat. |
| 1 | 1-1:1 | 750 | one token. | 토큰 하나. | Land on “one”, quite flat. |
| 2 | 1-1:2 | 700 | Token. | 토큰. | Same pitch, same weight. |
| 3 | 1-1:3 | 700 | Token. | 토큰. | Repeat without accelerating. |
| 4 | 1-1:4 | 700 | Again. | 또. | A slight drop, then silence. |
| 5 | 1-1:5 | 900 | Each time, | 그때마다 | Pick up into the list. |
| 6 | 1-1:6 | 1300 | useful replies, | 좋은 답변도, | Keep the list open. |
| 7 | 1-1:7 | 1700 | failed tool calls, idle chat, | 실패한 도구 호출도, 잡담도 | Give both equal weight. |
| 8 | 1-1:8 | 1300 | all feed the next token. | 모두 다음 토큰의 입력이 됩니다. | Stress “next” and close the list. |
| 9 | 1-1:9 | 1800 | Long inputs cost us twice. | 입력이 길어지면 두 가지가 문제입니다. | A clean turn on “twice”. |
| 10 | 1-1:10 | 3000 | First, accuracy. Too much context can muddy clear choices. | 먼저 정확도죠. 한꺼번에 따질 게 많아지면 뻔하던 답도 헷갈리기 시작합니다. | Let “accuracy” stand alone. Settle on “clear choices”. |
| 11 | 1-1:11 | 2400 | Then money. Ten times the input, ten times the charge. | 다음은 비용입니다. 입력이 열 배면 입력 요금도 열 배죠. | Keep the two halves level. Give the arithmetic room. |
| 12 | 1-1:12 | 1500 | Same tiny tool call. | 똑같이 간단한 도구 호출 한 번에도요. | An afterthought, dry and brief. |
| 13 | 1-1:13 | 1800 | So we tidy up. | 그래서 컨텍스트를 정리합니다. | Lighten slightly. |
| 14 | 1-1:14 | 2600 | Summarise what matters. Bin the rest. | 필요한 내용만 추려 요약하고 나머지는 버립니다. | Two plain instructions, a touch quicker on “bin”. |
| 15 | 1-1:15 | 2400 | That’s context compaction. | 이걸 컨텍스트 압축이라고 합니다. | Leave a breath before the qualification. |

## 1-2 · What survives a summary

Take 19–21 as one thought, with minimal pauses.

| Step | Chapter:local | Hold (ms) | English voice | 한국어 자막 | Delivery |
|---:|:---|---:|:---|:---|:---|
| 16 | 1-2:16 | 1600 | It’s lossy, of course. | 물론 압축엔 손실이 따릅니다. | Quiet, as if it goes without saying. |
| 17 | 1-2:17 | 1700 | Hard-won lessons, | 애써 얻은 교훈도, | Hold the thought open. |
| 18 | 1-2:18 | 1900 | even vital rules, can disappear. | 꼭 지켜야 할 지침도 요약에서 빠질 수 있죠. | Lean on “vital”, then resolve. |
| 19 | 1-2:19 | 1600 | So you write down what must not be forgotten. | 그러니 잊으면 안 될 내용은 기록해 둡니다. | Keep the phrase quick and light. |
| 20 | 1-2:20 | 1800 | Right on disk, outside the chat. | 채팅 밖 파일에 남겨 두는 거죠. | Land on “disk” and move on. |
| 21 | 1-2:21 | 1900 | It reloads after every compaction. | 압축할 때마다 다시 불러오도록요. | Stress “every” lightly. |

## 1-3 · The price of printing “OK”

Keep 24 and 25 connected. Save the pause for the last sentence of 25.

| Step | Chapter:local | Hold (ms) | English voice | 한국어 자막 | Delivery |
|---:|:---|---:|:---|:---|:---|
| 22 | 1-3:22 | 3200 | Every other week, it seems, a new frontier model | 한 주 걸러 한 주꼴로 새 최상위 모델이 나옵니다. | A mild aside on “it seems”. Carry on. |
| 23 | 1-3:23 | 3400 | solves in hours what seemed unthinkable a few years ago. | 몇 년 전만 해도 상상하기 힘들던 문제를 몇 시간 만에 풀죠. | Take the achievement seriously. No hint of the joke yet. |
| 24 | 1-3:24 | 2800 | It’s great at emitting simple tool calls—listing files, printing ‘OK’— | 간단한 도구 호출을 찍는 일도 참 잘하고, | Read “okay” and carry straight on. |
| 25 | 1-3:25 | 3800 | and just as good at solving a Millennium Problem. Both cost the exact same price. | 밀레니엄 문제를 푸는 일도 잘합니다. 둘의 가격은 똑같죠. | Stay deadpan. Pause briefly before “Both”. |
| 26 | 1-3:26 | 2800 | Other models are available. | 물론 다른 모델도 많습니다. | Dead straight, like a familiar disclaimer. |
| 27 | 1-3:27 | 3000 | They vary in ability and price. | 역량도, 가격도 제각각입니다. | An even pair. Let the price land second. |
| 28 | 1-3:28 | 3000 | Set the brands aside. Four tiers will do. | 브랜드를 빼고 역량별로 묶어 보죠. 네 등급이면 됩니다. | Give “four” a little weight. |
| 29 | 1-3:29 | 3400 | Rename a file? The cheapest will do. | 파일 이름 바꾸기요? 제일 싼 모델이면 됩니다. | Ask lightly. Answer without hesitation. |
| 30 | 1-3:30 | 3400 | Missing null check? One tier up is plenty. | 널 체크 하나 빠뜨린 정도면 한 단계 위로도 충분하죠. | Read “null” as a word. Rest on “plenty”. |
| 31 | 1-3:31 | 3400 | Tracing a race takes rather more thought. | 경쟁 상태의 원인을 찾으려면 좀 더 깊이 따져야겠죠. | Slow slightly on “rather more”. |
| 32 | 1-3:32 | 3600 | Proving a queue is lock-free? I’d pay for the best. | 큐가 락 프리임을 증명하라면요? 저라면 돈을 더 내고 최상위 모델을 쓰겠습니다. | Give “I’d pay” a quiet conviction. The premium finally makes sense. |
| 33 | 1-3:33 | 6600 | Match the right model to each task, and you accomplish the exact same work at a fraction of the cost. | 적재적소에 모델을 배치하는 것만으로도 같은 과제를 훨씬 저렴한 비용으로 달성할 수 있습니다. | Give “same work” and “fraction” equal weight. |

## 2-1 · Doing it all by hand

Build the pressure through 37. Slow down at 38 and leave a beat before the name at 39.

| Step | Chapter:local | Hold (ms) | English voice | 한국어 자막 | Delivery |
|---:|:---|---:|:---|:---|:---|
| 34 | 2-1:0 | 6800 | Compact the context. Save the rules to disk. Match the model to the job. Simple enough. | 컨텍스트는 압축하고, 지침은 파일에 남기고, 일에 맞는 모델을 고릅니다. 간단하죠. | Three even phrases. Give “simple enough” a trace of doubt. |
| 35 | 2-1:1 | 7600 | With one or two tasks, compacting, taking notes, and picking models by hand is simple. | 할 일이 한두 개뿐일 때는 손으로 압축하고, 기록하고, 모델을 분류하는 일이 간단합니다. | Keep the three actions even and unhurried. |
| 36 | 2-1:2 | 7200 | As the work piles up, keeping every rule and context straight quickly gets heavy. | 하지만 일이 늘어나기 시작하면, 맥락과 지침을 챙기는 것만으로도 점점 버거워집니다. | Pick up the pace as the work piles up. |
| 37 | 2-1:3 | 8400 | And when dozens of tasks run in parallel, managing all of this by hand breaks down. | 수십 개의 작업을 동시에 진행해야 할 때가 되면, 이 모든 걸 수동으로 챙기기는 불가능해집니다. | Hold steady through the misses. Land firmly on “breaks down”. |
| 38 | 2-1:4 | 6400 | Good engineering really shouldn’t depend on how quick your reflexes are. | 좋은 소프트웨어를 만드는 일이 사람의 순발력에 달려 있어선 곤란하죠. | Let the pace drop. Put the weight on “reflexes”. |
| 39 | 2-1:5 | 7000 | So we built those three habits into the system. Meet Werkschaft. | 그래서 세 가지 습관을 아예 시스템에 담았습니다. Werkschaft입니다. | Leave a full beat before the name. No launch flourish. |

## 2-2 · You, the lead, and workers

Three roles, one phrase each. Then a quiet conversation with everything else out of sight.

| Step | Chapter:local | Hold (ms) | English voice | 한국어 자막 | Delivery |
|---:|:---|---:|:---|:---|:---|
| 40 | 2-2:0 | 1800 | Only three roles to know: | 알아야 할 역할은 딱 셋입니다. | A plain heading. Leave the colon open. |
| 41 | 2-2:1 | 1200 | you, | 당신, | Light, with a lift. |
| 42 | 2-2:2 | 1300 | your lead, | 리드, | Same weight as “you”. |
| 43 | 2-2:3 | 2100 | and the workers behind it. | 그리고 뒤에서 일하는 워커죠. | Close the list gently. |
| 44 | 2-2:4 | 3400 | You simply tell the lead what you want built—in plain English, | 당신은 리드에게 원하는 일을 평범한 말로 주문하면 됩니다. | Relaxed. A small pause at the dash. |
| 45 | 2-2:5 | 2200 | as if talking to a colleague. | 동료에게 말하듯 말이죠. | Conversational, finish the thought. |
| 46 | 2-2:6 | 5800 | Compaction, notes, splitting the work, independent checks—the lead handles all of that under the surface. | 압축, 기록 정리, 작업 분배, 독립 검증까지 전부 리드가 물밑에서 알아서 처리합니다. | Even list, then slow for “under the surface”. |
| 47 | 2-2:7 | 3200 | All you have to do is have a clear conversation. | 당신이 할 일은 우아하게 대화를 나누는 것뿐이죠. | Warm and unhurried. |

## 2-3 · Questions 3+1 and the live Whiteboard

Keep the examples deadpan: apples, chainsaws, parfait. Let the scroll hunt sound tiring and the Whiteboard sound like relief.

| Step | Chapter:local | Hold (ms) | English voice | 한국어 자막 | Delivery |
|---:|:---|---:|:---|:---|:---|
| 48 | 2-3:0 | 3200 | There is one thing worth knowing, though: questions. | 다만 한 가지는 알아두면 좋습니다. 질문이죠. | A beat before “questions”. |
| 49 | 2-3:1 | 6600 | What matters most is getting what’s in your head across cleanly. Every card the lead raises is one of three kinds—plus a final check. | 결국 중요한 건 당신 머릿속 의도를 AI가 오해 없이 이해하는 일입니다. 리드가 올리는 카드는 셋 중 하나, 그리고 마지막 확인까지 네 종류입니다. | Settle on “cleanly”. Count the kinds without rushing. |
| 50 | 2-3:2 | 3800 | ‘I’ll classify apples as fruit’—settled facts are simply recorded. | '사과를 과일로 분류하겠습니다' 같은 당연한 사실은 조용히 기록합니다. | Quote it flat, as if it were obvious. |
| 51 | 2-3:3 | 5000 | A hundred trees to fell by Friday? The lead picks the chainsaw over the axe and logs why. | 금요일까지 나무 백 그루를 베야 하면 도끼 대신 전기톱을 고르고 이유를 남기죠. | Dry. Let “logs why” carry the point. |
| 52 | 2-3:4 | 5600 | Strawberries or bananas on your parfait? The lead recommends strawberries and explains why—then waits. | 파르페에 딸기를 올릴까요, 바나나를 올릴까요? 리드가 이유를 들어 딸기를 추천하고 기다립니다. | Genuine question. Stop after “waits”. |
| 53 | 2-3:5 | 3800 | Taste and priorities are yours. Today, let’s go with bananas. | 취향과 우선순위는 당신 몫이죠—오늘은 바나나로 골라 봅니다. | Cheerful on “bananas”, not comic. |
| 54 | 2-3:6 | 5400 | And once the work lands, one last check card arrives: ‘Did you get your parfait with bananas on top?’ | 일이 끝나면 확인 카드가 하나 옵니다. '바나나가 올라간 파르페를 잘 받으셨나요?' | Read the question kindly. |
| 55 | 2-3:7 | 3600 | You verify you got what you asked for before anything closes. | 고른 그대로 나왔는지 확인해야 비로소 마무리됩니다. | Stress “you”. |
| 56 | 2-3:8 | 3800 | Great—you answered the questions. Meanwhile the lead kept working… | 좋아요, 질의응답은 마쳤습니다. 그사이 리드는 계속 일을 이어갔고… | Let the end trail off. |
| 57 | 2-3:9 | 5800 | …and wait, where was that answer again? Scrolling up and down through eight hundred lines of logs gets old fast. | …어, 아까 그 답변이 어디 있었죠? 로그 800줄을 위아래로 뒤지는 건 금방 지칩니다. | Slightly lost, then weary. |
| 58 | 2-3:10 | 6600 | That’s what the live Whiteboard is for. Open questions and agreed decisions stay together by topic, right beside a running summary. | 그래서 라이브 화이트보드가 있습니다. 답해야 할 질문과 합의된 내용이 주제별로 한 화면에 모이죠. | Relief. Then clear and orderly. |
| 59 | 2-3:11 | 3600 | Answer at a glance—zero scrolling—and the lead keeps moving. | 한눈에 확인하고 답하면 스크롤 없이 리드가 바로 이어서 움직입니다. | Brisk. |

## 2-4 · Tier routing and the cockpit

Say “extra large” for xlarge, “eighty-two point seven billion” and “ninety-five point three per cent”.

| Step | Chapter:local | Hold (ms) | English voice | 한국어 자막 | Delivery |
|---:|:---|---:|:---|:---|:---|
| 60 | 2-4:0 | 5400 | Remember those four tiers? Every playbook asks for small, medium, large, or xlarge—never a hardcoded model. | 1부에서 나눈 네 등급 기억하시죠? 모든 플레이북은 특정 모델이 아니라 small, medium, large, xlarge 티어를 부릅니다. | Say “extra large” for xlarge. |
| 61 | 2-4:1 | 4200 | The live routing graph wires each tier across Claude, Codex, and Gemini. | 실시간 라우팅 그래프가 각 티어를 Claude, Codex, Gemini로 연결해 주죠. | Three names, equal weight. |
| 62 | 2-4:2 | 5400 | Which model writes clearer prose or catches subtler bugs shifts every few weeks—or a quota runs thin. | 글을 더 잘 쓰는 모델, 버그를 더 잘 잡는 모델은 몇 주마다 바뀌고, 한도가 빠듯해질 때도 있습니다. | Matter of fact. Slow at “quota runs thin”. |
| 63 | 2-4:3 | 4000 | Rewire a route once, and every playbook inherits the change. | 라우팅을 한 번만 바꾸면 모든 플레이북에 즉시 반영됩니다. | Stress “once”. |
| 64 | 2-4:4 | 4400 | One cockpit tracks every provider’s usage, cache hits, and quota resets. | 로컬 콕핏 한 곳에서 서비스별 사용량과 캐시 적중률, 한도 초기화 시각까지 확인합니다. | Level list. |
| 65 | 2-4:5 | 6200 | We build Werkschaft with Werkschaft—logging 82.7 billion tokens over 35 days at a 95.3% cache hit rate. | 저희도 Werkschaft로 Werkschaft를 만들며 35일간 827억 토큰을 95.3% 캐시 적중률로 돌렸습니다. | “Eighty-two point seven billion”. Understate it. |

## 2-5 · More inside, just ask, and the close

A quick list, one spoken request, then a slow and quiet finish.

| Step | Chapter:local | Hold (ms) | English voice | 한국어 자막 | Delivery |
|---:|:---|---:|:---|:---|:---|
| 66 | 2-5:0 | 1800 | And there’s much more inside— | 이 밖에도 훨씬 더 많은 도구가 들어 있습니다. | Open and quick. |
| 67 | 2-5:1 | 2200 | ticket maps, commit graphs, | 티켓 맵, Git 그래프, | Keep the list moving. |
| 68 | 2-5:2 | 2400 | live file previews, lock timelines, | 파일 프리뷰, 락 타임라인, | Same rhythm. |
| 69 | 2-5:3 | 2600 | trackers, wikis, terminals, and more. | 트래커, 위키, 터미널까지요. | Close the list. |
| 70 | 2-5:4 | 3000 | You don’t need to memorize menus or config files. | 메뉴나 설정 파일을 외울 필요는 없습니다. | Reassuring. |
| 71 | 2-5:5 | 2800 | The agent knows Werkschaft best—just ask: | Werkschaft를 가장 잘 아는 건 에이전트 본인이니까요. 그냥 물어보세요. | Lead into the quote. |
| 72 | 2-5:6 | 6000 | ‘Make review lighter for docs, and show me what else I can tune.’ | '문서 리뷰는 좀 가볍게 해 주고, 또 바꿀 수 있는 기능도 알려 줘.' | A normal request, not a command voice. |
| 73 | 2-5:7 | 4400 | Compaction, routing, notes, follow-ups—the cockpit handles the routine. | 압축도, 라우팅도, 기록 정리도 콕핏이 챙깁니다. | Even, almost throwaway. |
| 74 | 2-5:8 | 3000 | You stay on the actual work. | 당신은 원래 하던 일에 그대로 집중하면 됩니다. | Quiet authority. |
| 75 | 2-5:9 | 6000 | Werkschaft. A local-first, multi-agent cockpit for working software engineers. | Werkschaft. 현업 소프트웨어 엔지니어를 위한 로컬 우선 멀티 에이전트 콕핏입니다. | Name, breath, then one level sentence. |
