# Build the Korean v3 deck from the approved EN v3 deck. Run: python3 -I build.py
import hashlib, importlib.util, json, re, sys
from pathlib import Path

B = Path(__file__).resolve().parent
D = B.parent          # deck-ko-v3
T = D.parent          # tour root (read-only)
SRC_SHA = '49c2f373e89e46c9fe74db3a42133946ee1a4990c29beadd0985c032cae2c6dd'


def mod(name):
    s = importlib.util.spec_from_file_location(name, B / (name + '.py'))
    m = importlib.util.module_from_spec(s)
    sys.dont_write_bytecode = True
    s.loader.exec_module(m)
    return m


S, A2 = mod('steps_ko'), mod('act2_map')
sha = lambda b: hashlib.sha256(b if isinstance(b, bytes) else b.encode()).hexdigest()
compact = lambda x: json.dumps(x, ensure_ascii=False, separators=(',', ':'))
pretty = lambda x: json.dumps(x, ensure_ascii=False, indent=2) + '\n'
syl = lambda t: len(re.findall('[가-힣]', t))

raw = (T / 'document.html').read_bytes()
assert sha(raw) == SRC_SHA
src = raw.decode()
EM = json.loads((T / 'narration-manifest.json').read_text())
EV = json.loads((T / 'voiceover-script.json').read_text())
assert len(EM['steps']) == len(EV['steps']) == len(S.STEPS) == 76
assert all(a['en'] == b['en'] for a, b in zip(EM['steps'], EV['steps']))

VOICE_TEXT = ' '.join(w for w, _ in S.VOICE)
assert VOICE_TEXT == A2.DICT and S.STEPS[72][0] == '‘' + VOICE_TEXT + '’'
VS = {'prefix': '/lead-tune ', 'words': [{'text': w, 'atMs': t} for w, t in S.VOICE]}
last = S.VOICE[-1][1]
assert S.STEP72_SETTLE == last + 680 + 440 + 260 + 800 and S.STEP72_HOLD > S.STEP72_SETTLE

# ---------- spoken text ----------
ALLOWED = re.compile(r'[가-힣 ,.?‘’“”]+')
TERMS = re.compile('|'.join(map(re.escape, sorted(S.READINGS, key=len, reverse=True))))
spoken = [TERMS.sub(lambda m: S.READINGS[m[0]], ko) for ko, _ in S.STEPS]
for i, t in enumerate(spoken):
    assert ALLOWED.fullmatch(t), (i, t)
RATE = 4.77  # syllables per second, measured on the v2 Aoede takes (1746 syllables in 366.2 s)
est = lambda t: round(syl(t) / RATE * 1000)

# ---------- text localisation ----------
LOOP = '.'.join(('127', '0', '0', '1'))      # must never reach the Korean files


def swap(sec, html, tx):
    used = set()

    def f(m):
        t = m[1]
        if t in tx:
            used.add(t)
            return tx[t]
        return t
    return re.sub(r'(?<=>)([^<>]+)(?=<)', f, html), used


def once(s, a, b, n=1):
    assert s.count(a) == n, (s.count(a), a[:90])
    return s.replace(a, b)


# Act 1 map: reuse the approved v2 Korean strings (ko.tsv indexes the v1.3.1 text nodes).
lst = json.loads((Path(__file__).resolve().parent / 'en-v1.3.1-nodes.json').read_text(encoding='utf-8'))
assert len(lst) == 801
tx1 = {}
for line in (B / 'ko.tsv').read_text().splitlines():
    i, rep = line.split(' ', 1)
    tx1[lst[int(i)]] = re.sub(r'^(\s*).*?(\s*)$', lambda a: a[1] + rep + a[2], lst[int(i)])
tx1.update({'uses 15s': '15초 유지', 'Turn ': '턴 ', 'staging ': '스테이징 ', 'so': '꼭', 'please': '부디', 'auth': '토큰',
            'timeout': '시간 초과', 'not': '유지'})
flood = {k: v for k, v in tx1.items() if '//' in k or k.startswith('… ') or '# proposed' in k or k == '2 findings'}
tx1.update({'Same work': '같은 일을', 'A fraction of the cost': '훨씬 적은 비용으로', 'FRONTIER CALLS': '최상위 모델 호출',
            'Solve Millennium Problem': '밀레니엄 난제 풀기', '$$$$ · FRONTIER': '$$$$ · 최상위', 'RATE': '요금',
            'PINNED NOTES': '고정 노트', 'DURABLE NOTES': '보관 노트', 'durable notes': '노트에 보관',
            'update notes': '노트 갱신', 'pin rules': '지침 저장',
            LOOP + ' · LOCAL MULTI-AGENT COCKPIT': '로컬 멀티 에이전트 콕핏'})

TOK = {2: '초과', 3: '고쳐 줘', 21: '시간 초과', 23: '스테이징', 24: '15초 유지', 25: '≠', 26: '30초', 27: '제발', 28: '기존', 29: 'v1 호환 유지',
       71: '아니', 72: '잠깐', 73: '왜', 74: '로그인', 75: '직후', 76: '갱신', 77: '실패', 82: '잠깐', 83: '어느', 84: 'TTL', 85: '이었지?'}


def act1(sec, b):
    b, used = swap(sec, b, tx1)
    b = re.sub(r'(<span class="tk (?:big|wall) [^"]+" data-i="(\d+)"[^>]*>)([^<>]+)', lambda a: a[1] + TOK.get(int(a[2]), a[3]), b)
    for x, y in [('>적용 · 30초 아님', '>30초 아님'), ('> 적용 · 30초 아님', '> · 30초 아님'), ('>프롬프트 · <b>4</b> 토큰', '>입력 <b>4</b>토큰'),
                 ('>아님</span><span class="tk wall u" data-i="26"', '>≠</span><span class="tk wall u" data-i="26"'),
                 ('>경쟁 테스트', '>경쟁 상태 테스트'), ('>제발<', '>꼭<')]:
        b = b.replace(x, y)
    return b, used


def payload(js):
    m = re.search(r'window\.S01 = ', js)
    data, n = json.JSONDecoder().raw_decode(js[m.end():])
    for t in data['toks']:
        t['t'] = tx1.get(t['t'], t['t'])
    data['toks'][2]['t'], data['toks'][3]['t'] = '초과', '고쳐 줘'
    ps = {'1': '인증 세션 갱신', '2': '토큰 요청 세션', '3': 'TTL 제한시간 만료', '4': '= 은 약', '5': '30초 60초 15초', '7': '발견 오류 초기화',
          '9': '재시도 복구 패치', '10': '30초? 60초? 15초? 90초?', '15': '30초 60초 15초'}
    assert set(ps) == set(data['PS'])
    for k, labels in ps.items():
        ws = labels.split()
        assert len(ws) == len(data['PS'][k])
        data['PS'][k] = [[w, p[1]] for w, p in zip(ws, data['PS'][k])]
    ro = {'Confident': '확신', 'Waiting': '대기 중', 'Softening': '흐려지는 판단', 'Guessing': '추측', 'Four-way tie': '네 후보가 비슷한 확률',
          'Clear signal restored': '다시 뚜렷해진 답'}
    data['readout'] = {k: ro[v] for k, v in data['readout'].items()}
    return js[:m.end()] + compact(data) + js[m.end() + n:]


def act2(sec, b):
    tx = {'s04-werkschaft-auto': A2.S04, 's05a-governance-whiteboard': dict(flood, **A2.S05A), 's05b': A2.S05B, 's06-just-ask-finale': A2.S06}[sec]
    if sec == 's04-werkschaft-auto':
        b = once(b, '<b>0</b><span>manual clicks</span>', '<span>수동 클릭</span><b>0</b><span>회</span>')
    if sec == 's05a-governance-whiteboard':
        b = once(b, ''.join('<span>%s</span>' % c for c in 'QUESTIONS'), '<span>질</span><span>문</span>')
    if sec == 's06-just-ask-finale':
        en = ''.join('<span class="wd6">%s</span>' % (w['text'] + (' ' if i < 12 else '')) for i, w in enumerate(EM['steps'][72]['voiceSync']['words']))
        ko = ''.join('<span class="wd6">%s</span>' % (w + (' ' if i < len(S.VOICE) - 1 else '')) for i, (w, _) in enumerate(S.VOICE))
        b = once(b, en, ko)
        span = lambda t: ' '.join('<span>%s</span>' % w for w in t.split())
        b = once(b, span('The plumbing runs itself.'), span('잔일은 알아서 돌아가고,'))
        b = once(b, span('You stay on the work.'), span('여러분은 일에만 집중하세요.'))
        b = once(b, 'data-step-meta="6" data-hold-ms="6000"', 'data-step-meta="6" data-hold-ms="%d"' % S.STEP72_HOLD)
    b, used = swap(sec, b, tx)
    return b, used


# ---------- assemble body ----------
head, rest = src.split('<body>', 1)
cut = rest.index('<script type="application/json" id="mg-narration-manifest">')
body, tail = rest[:cut], rest[cut:]
_, scripts = tail.split('</script>', 1)
parts = re.split(r'(?=<section )', body)
out, unused = [parts[0]], {}
for p in parts[1:]:
    sid = re.search(r'id="([^"]+)"', p)[1]
    f, tx = (act1, {}) if sid[:3] in ('s01', 's03') else (act2, {'s04-werkschaft-auto': A2.S04, 's05a-governance-whiteboard': A2.S05A, 's05b': A2.S05B, 's06-just-ask-finale': A2.S06}[sid])
    p, used = f(sid, p)
    out.append(p)
    unused[sid] = sorted(set(tx) - used)
body = ''.join(out)

# ---------- scripts ----------
scripts = payload(scripts)
fallback = re.search(r'return (\{"prefix":"/lead-tune ".*?\]\});?\}\)\(\)', scripts)
scripts = scripts.replace(fallback[1], compact(VS))
for a, b in [
    ('Prev (←)', '이전 (←)'), ('Play/Stop (Space)', '재생 / 정지 (스페이스)'), ('Next (→)', '다음 (→)'), ('Replay (R)', '처음부터 재생 (R)'),
    ("'Chapter '", "'장 '"), ("'Scrub'", "'재생 위치'"), ("'CC', 'Captions (C)'", "'자막', '자막 설정 (C)'"),
    ("var o = ['off', 'en', 'ko', 'both']", "var o = ['off', 'ko', 'en', 'both']"), ("'90s?'", "'90초?'"),
    ("CTR.title.text('FRONTIER CALLS')", "CTR.title.text('최상위 모델 호출')"), ("CTR.title.text('TIER MIX')", "CTR.title.text('등급별 배정')"),
    ("var REQ='Refactor token refresh and check for race conditions.'", "var REQ='" + A2.S04['Refactor token refresh and check for race conditions.'] + "'"),
    ("lno.text('L '+ln+' / 840')", "lno.text(ln+' / 840줄')"),
    ("t4e.text(fl>0.5?'ready':'todo')", "t4e.text(fl>0.5?'준비':'할 일')"), ("'waiting '+mmss", "'대기 '+mmss"),
    ('[1400,1700,1800,1900,1500,2200,5528,3400,1500,3000]', '[1400,1700,1800,1900,1500,2200,%d,3400,1500,3000]' % S.STEP72_SETTLE),
]:
    if a.startswith('var REQ') and a not in scripts:
        a, b = a.replace("'", '"'), b.replace("'", '"')
    scripts = once(scripts, a, b)

# ---------- head ----------
mono = '"JetBrains Mono", "SF Mono", ui-monospace, monospace'
krmono = '"D2Coding ligature", ' + mono
sans = '"Apple SD Gothic Neo", AppleGothic, Inter, "SF Pro Display", system-ui, sans-serif'
TITLE = 'Werkschaft 둘러보기 · 1부와 2부'
head = once(head, 'lang="en"', 'lang="ko"')
head = once(head, EM['title'], TITLE)
head = re.sub(r'(?:ui-rounded,)?(?:ui-monospace|"JetBrains Mono"|system-ui|-apple-system|"Inter"|"Pretendard")[^;}\n]*?(?:sans-serif|(?<!ui-)monospace)',
              lambda a: sans if a[0].endswith('sans-serif') else krmono, head)
css = (B / 'ko3.css').read_text().replace('LATMONO', mono).replace('KRMONO', krmono).replace('KRSANS', sans)
head = once(head, '</head>', '<style data-slot="ko-typography">\n' + css + '</style>\n</head>')

# ---------- timing ----------
hold = [s['defaultHoldMs'] for s in EM['steps']]
hold[72] = S.STEP72_HOLD
start = [sum(hold[:i]) for i in range(76)]
settle = list(EM['motion']['settleMs'])
settle[72] = S.STEP72_SETTLE

# ---------- voiceover-script.md ----------
CH = EM['scenes'][0]['chapters']
order = [c['id'] for c in CH]
rng = {c['id']: c['range'] for c in CH}
assert list(S.CHAPTERS) == order
VOICE_META = {
    'persona': '차분하고 또렷한 한국어 여성 내레이션. 동료에게 설명하는 숙련된 엔지니어의 말투로, 과장 없이 읽습니다.',
    'language': 'ko-KR', 'syllablesPerSecond': RATE, 'ccSubtitleLanguages': ['ko', 'en'],
}
VTITLE = 'Werkschaft 둘러보기 · 한국어 내레이션 v3'
rowof = lambda i: (S.STEPS[i][0], spoken[i], S.STEPS[i][1])
sec1 = lambda ms: '%.2f' % (ms / 1000)
md = ['# ' + VTITLE, '', '**한국어 음성 · ko-KR · 8개 장 · 76단계 · 자막 한국어와 영어**', '', VOICE_META['persona'],
      '단계가 바뀌어도 문장이 이어지면 한 호흡으로 읽습니다. 설명은 말로 하고, 움직임은 화면에 맡깁니다.', '',
      '## 읽는 시간', '', '화면 시간은 모두 **%s초**입니다. 음절 %d개를 초당 %.2f음절로 읽으면 쉼을 빼고 약 **%s초**가 걸립니다. 화면 시간은 녹음 전 기준이며, 녹음한 뒤 실제 길이에 맞춰 다시 정합니다.' % (sec1(sum(hold)), sum(map(syl, spoken)), RATE, sec1(sum(map(est, spoken)))), '',
      '| 장 | 단계 | 표기 글자 수 | 낭독 음절 수 | 화면 시간(초) | 예상 낭독(초) | 차이(초) |', '|:--|:--|--:|--:|--:|--:|--:|']
for c in order:
    a, z = rng[c]
    r = range(a, z + 1)
    h, e = sum(hold[i] for i in r), sum(est(spoken[i]) for i in r)
    md.append('| %s | %d–%d | %d | %d | %s | %s | %s |' % (c, a, z, sum(len(S.STEPS[i][0]) for i in r), sum(syl(spoken[i]) for i in r), sec1(h), sec1(e), ('%+.2f' % ((e - h) / 1000)).replace('-', '−')))
md += ['', '## 맞춰 읽을 곳', '',
       '- 0–8단계는 한 번에 이어서 녹음합니다. 짧게 반복하는 1–4단계는 원래 박자를 지킵니다.',
       '- 35–37단계는 박자가 점점 빨라져도 말은 서두르지 않습니다.',
       '- 40–43단계와 44–45단계, 66–69단계는 각각 한 문장처럼 잇습니다.',
       '- 72단계의 어절 %d개는 `/lead-tune ` 뒤에 `voiceSync.words[].atMs` 시각에 맞춰 하나씩 나타납니다. 지금 값은 임시이며, 녹음한 음성에서 잰 어절 시작 시각으로 바꿉니다. 음성은 늘이거나 줄이지 않습니다.' % len(S.VOICE),
       '- 화면에는 영문 이름과 숫자를 그대로 쓰고, 음성은 `voiceover-script.json`의 `spokenKo`를 씁니다. 읽는 법은 `tts-readings.json`에 있습니다.', '']
for c in order:
    a, z = rng[c]
    md += ['## %s · %s' % (c, S.CHAPTERS[c]), '', '| 단계 | 장:단계 | 화면 시간(ms) | 한국어 내레이션 | 낭독 지침 |', '|---:|:---|---:|:---|:---|']
    for i in range(a, z + 1):
        md.append('| %d | %s:%d | %d | %s | %s |' % (i, c, EM['steps'][i]['localStep'], hold[i], S.STEPS[i][0], S.STEPS[i][1]))
    md.append('')
md = '\n'.join(md)
MD_SHA = sha(md)

# ---------- voiceover-script.json ----------
vsteps = []
for i, x in enumerate(EV['steps']):
    ko, sp, note = rowof(i)
    y = {'index': i, 'id': EM['steps'][i]['id'], 'step': i, 'chapter': x['chapter'], 'localStep': x['localStep'], 'defaultHoldMs': hold[i], 'settleMs': settle[i],
         'ko': ko, 'spokenKo': sp, 'en': x['en'], 'deliveryNote': note, 'wordCount': len(ko.split()), 'syllables': syl(sp), 'estimatedSpeakMs': est(sp)}
    if i == 72:
        y['voiceSync'], y['motionRate'] = VS, 1.0
    vsteps.append(y)


def stats(rows):
    return {'totalSteps': len(rows), 'totalHoldMs': sum(r['defaultHoldMs'] for r in rows), 'totalWordsKo': sum(r['wordCount'] for r in rows),
            'totalCharsKo': sum(len(r['ko']) for r in rows), 'totalCharsSpokenKo': sum(len(r['spokenKo']) for r in rows),
            'totalSyllables': sum(r['syllables'] for r in rows), 'estimatedTotalSpeakMs': sum(r['estimatedSpeakMs'] for r in rows),
            'maxKoChars': max(len(r['ko']) for r in rows), 'maxEnChars': max(len(r['en']) for r in rows)}


chapters = [{'id': c, 'title': S.CHAPTERS[c], 'firstStep': rng[c][0], 'lastStep': rng[c][1]} for c in order]
vjson = pretty({
    'version': EV['version'], 'title': VTITLE, 'voice': VOICE_META, 'voiceoverScript': {'path': 'voiceover-script.md', 'sha256': MD_SHA},
    'readings': 'tts-readings.json', 'chapters': chapters,
    'stats': dict(stats(vsteps), perChapter=[dict(chapter=c, firstStep=rng[c][0], lastStep=rng[c][1], **stats(vsteps[rng[c][0]:rng[c][1] + 1])) for c in order]),
    'steps': vsteps})

# ---------- manifest ----------
m = json.loads(json.dumps(EM))
m['title'] = m['scenes'][0]['title'] = TITLE
m['language'] = 'ko-KR'
m['totalMs'] = sum(hold)
m['motion']['settleMs'] = settle
m['note'] = ('한국어판 v3. 영어 v3의 76단계, 8개 장, 6개 장면과 움직임을 그대로 유지합니다. ko는 한국어 내레이션이자 자막, en은 영어 원문 자막입니다. '
             'cue는 영어 제작 지시, wordCount는 한국어 어절 수, estimatedSpeakMs는 초당 4.77음절 기준입니다. defaultHoldMs는 녹음 전 임시 값입니다. '
             '72단계의 voiceSync는 /lead-tune 뒤에 어절이 나타나는 시각이며, 녹음한 음성에서 잰 값으로 바꿉니다.')
vo = m['voiceoverScript']
vo.clear()
vo.update({'path': 'voiceover-script.md', 'sha256': MD_SHA, 'jsonPath': 'voiceover-script.json', 'jsonSha256': sha(vjson), 'version': EV['version'], 'title': VTITLE,
           'voice': VOICE_META, 'steps': 76, 'overlays': EM['voiceoverScript']['overlays']})
for c in m['scenes'][0]['chapters']:
    c['title'] = S.CHAPTERS[c['id']]
SLOT = {'s01-decay-and-compaction': '컨텍스트 압축과 모델 배정', 's03-manual-osu': S.CHAPTERS['2-1'], 's04-werkschaft-auto': S.CHAPTERS['2-2'],
        's05a-governance-whiteboard': S.CHAPTERS['2-3'], 's05b': S.CHAPTERS['2-4'], 's06-just-ask-finale': S.CHAPTERS['2-5']}
for s in m['slots']:
    r = range(s['startStep'], s['endStep'] + 1)
    s['title'], s['settleMs'], s['totalMs'] = SLOT[s['id']], [settle[i] for i in r], sum(hold[i] for i in r)
for i, s in enumerate(m['steps']):
    ko, sp, note = rowof(i)
    s.update(ko=ko, defaultHoldMs=hold[i], startMs=start[i], deliveryNote=note, wordCount=len(ko.split()), estimatedSpeakMs=est(sp))
    for z in ('beats', 'segments'):
        m['scenes'][0][z][i].update(ko=ko, startMs=start[i], durationMs=hold[i])
m['steps'][72].update(voiceSync=VS, motionRate=1.0, cue=EM['steps'][72]['cue'].replace('Thirteen', 'Eleven'))
for s in m['steps']:
    s['cue'] = s['cue'].replace(LOOP + ' · ', '').replace(LOOP, 'the tagline')
for o in m['sceneData']['s03-manual-osu']['beatmap']:
    o['label'] = tx1.get(o['label'], o['label'])
man = compact(m)
assert '</' not in man

deck = head + '<body>' + body + '<script type="application/json" id="mg-narration-manifest">' + man + '</script>' + scripts

# ---------- readings ----------
uses = {k: [i for i, (ko, _) in enumerate(S.STEPS) if k in TERMS.findall(ko)] for k in S.READINGS}
assert all(uses.values()), uses
readings = pretty({
    'version': 1, 'language': 'ko-KR', 'appliesTo': 'voiceover-script.json steps[].ko -> steps[].spokenKo',
    'rule': 'Replace every key with its reading in one pass, longest key first. Leave all other text unchanged.',
    'allowedSpokenPattern': '^[가-힣 ,.?‘’“”]+$', 'voiceoverScriptSha256': MD_SHA,
    'tts': {'model': 'google/gemini-3.8-flash-tts', 'voice': 'Aoede', 'responseFormat': 'wav',
            'instructions': '차분하고 또렷한 한국어 여성 내레이션으로 원문만 자연스러운 속도로 읽어 주세요.'},
    'readings': S.READINGS, 'usedInSteps': uses})

for name, data in {'document.html': deck, 'preview/index.html': deck, 'voiceover-script.md': md, 'voiceover-script.json': vjson,
                   'narration-manifest.json': pretty(m), 'tts-readings.json': readings}.items():
    p = D / name
    p.parent.mkdir(exist_ok=True)
    p.write_bytes(data.encode())
print('document', len(deck.encode()), 'syllables', sum(map(syl, spoken)), 'speech', sum(map(est, spoken)) / 1000, 'hold', sum(hold) / 1000)
print('unused Act 2 keys:', compact(unused))
