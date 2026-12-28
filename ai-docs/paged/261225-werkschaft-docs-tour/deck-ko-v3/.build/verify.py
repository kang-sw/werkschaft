# Static checks for the Korean v3 deck. Run: python3 -I verify.py   (no browser)
import hashlib, json, re, subprocess, tempfile
from html.parser import HTMLParser
from pathlib import Path

B = Path(__file__).resolve().parent
D, T = B.parent, B.parents[1]
rd = lambda p: p.read_text(encoding='utf8')
sha = lambda p: hashlib.sha256(p.read_bytes()).hexdigest()
fails = []


def ok(name, cond, info=''):
    print('PASS' if cond else 'FAIL', name, info)
    if not cond:
        fails.append(name)


en, ko = rd(T / 'document.html'), rd(D / 'document.html')
ok('source sha', sha(T / 'document.html').startswith('49c2f373e89e46c9'))
SCR = re.compile(r'<script\b([^>]*)>(.*?)</script>', re.S)


def scripts(h):
    return [(a, s) for a, s in SCR.findall(h[h.index('<body>'):])]


se, sk = scripts(en), scripts(ko)
ok('script count equal', len(se) == len(sk), len(sk))
bad = n = 0
with tempfile.TemporaryDirectory() as td:
    for i, (a, s) in enumerate(sk):
        if 'application/json' in a:
            json.loads(s)
            continue
        f = Path(td) / ('%d.js' % i)
        f.write_text(s)
        r = subprocess.run(['node', '--check', str(f)], capture_output=True, text=True)
        n += 1
        if r.returncode:
            bad += 1
            print(i, r.stderr[:400])
ok('node --check', bad == 0, '%d scripts' % n)


class P(HTMLParser):
    def __init__(s):
        super().__init__(convert_charrefs=True)
        s.t = []

    def handle_starttag(s, t, a):
        a = dict(a)
        a.pop('lang', None)
        s.t.append((t, tuple(sorted(a.items()))))

    def handle_endtag(s, t):
        s.t.append(('/' + t,))


def tags(h):
    p = P()
    p.feed(re.sub(SCR, '', h[h.index('<body>'):]))
    return p.t


te, tk = tags(en), tags(ko)
import difflib
diff = []
ce, ck = [str(x) for x in te], [str(x) for x in tk]
a = 0
while a < min(len(ce), len(ck)) and ce[a] == ck[a]:
    a += 1
z = 0
while z < min(len(ce), len(ck)) - a and ce[-1 - z] == ck[-1 - z]:
    z += 1
for t, i1, i2, j1, j2 in difflib.SequenceMatcher(None, ce[a:len(ce) - z], ck[a:len(ck) - z], autojunk=False).get_opcodes():
    if t != 'equal':
        diff.append((t, sorted(set(ce[a + i1:a + i2])), sorted(set(ck[a + j1:a + j2])), i2 - i1, j2 - j1))
print('markup differences EN -> KO (tags and attributes only):')
for d in diff:
    print('  ', d)
ok('svg count equal', en.count('<svg') == ko.count('<svg'), ko.count('<svg'))

emb = json.loads(re.search(r'id="mg-narration-manifest">(.*?)</script>', ko, re.S)[1])
man, voi, ENM = json.loads(rd(D / 'narration-manifest.json')), json.loads(rd(D / 'voiceover-script.json')), json.loads(rd(T / 'narration-manifest.json'))
rdg = json.loads(rd(D / 'tts-readings.json'))
md = rd(D / 'voiceover-script.md')
ok('embedded manifest == narration-manifest.json', emb == man)
R = [[0, 15], [16, 21], [22, 33], [34, 39], [40, 47], [48, 59], [60, 65], [66, 75]]
ok('chapter ranges', [c['range'] for c in man['scenes'][0]['chapters']] == R == [[c['firstStep'], c['lastStep']] for c in voi['chapters']])
rows = re.findall(r'^\| (\d+) \| (\S+?):(\d+) \| (\d+) \| (.*?) \| (.*?) \|$', md, re.M)
ok('76 steps everywhere', len(man['steps']) == len(voi['steps']) == len(rows) == len(man['scenes'][0]['beats']) == len(man['scenes'][0]['segments']) == 76)
ok('md chapter headings', len(re.findall(r'^## \d-\d · ', md, re.M)) == 8)
par = True
for i, (m, v, r, e) in enumerate(zip(man['steps'], voi['steps'], rows, ENM['steps'])):
    b, s = man['scenes'][0]['beats'][i], man['scenes'][0]['segments'][i]
    good = (m['step'] == v['step'] == v['index'] == int(r[0]) == i and m['ko'] == v['ko'] == r[4] == b['ko'] == s['ko'] and m['en'] == v['en'] == e['en'] == b['en'] == s['en']
            and m['id'] == v['id'] == e['id'] == b['id'] and m['chapter'] == v['chapter'] == r[1] == e['chapter'] and m['localStep'] == v['localStep'] == int(r[2]) == e['localStep']
            and m['defaultHoldMs'] == v['defaultHoldMs'] == int(r[3]) == b['durationMs'] and m['startMs'] == b['startMs'] == s['startMs'] == sum(x['defaultHoldMs'] for x in man['steps'][:i])
            and man['motion']['settleMs'][i] == v['settleMs'])
    if not good:
        par = False
        print('  parity', i)
ok('step parity html/manifest/json/md, en verbatim', par)
ok('totalMs', man['totalMs'] == sum(x['defaultHoldMs'] for x in man['steps']) == sum(s['totalMs'] for s in man['slots']), man['totalMs'])
hold = []
for sec in re.split(r'(?=<section )', ko[ko.index('<body>'):ko.index('id="mg-narration-manifest"')])[1:]:
    hold += [int(x) for x in re.findall(r'data-hold-ms="(\d+)"', sec)]
ok('DOM data-hold-ms == manifest', hold == [x['defaultHoldMs'] for x in man['steps']])
ms = sha(D / 'voiceover-script.md')
ok('md sha pinned (html, manifest, json, readings)', emb['voiceoverScript']['sha256'] == man['voiceoverScript']['sha256'] == voi['voiceoverScript']['sha256'] == rdg['voiceoverScriptSha256'] == ms)
ok('json sha pinned', man['voiceoverScript']['jsonSha256'] == sha(D / 'voiceover-script.json'))
ok('document == preview', (D / 'document.html').read_bytes() == (D / 'preview/index.html').read_bytes())

VS = man['steps'][72]['voiceSync']
spans = re.findall(r'<span class="wd6">([^<]*)</span>', ko)
ok('step 72 spans == words', [s.strip() for s in spans] == [w['text'] for w in VS['words']] and all(s.endswith(' ') for s in spans[:-1]) and not spans[-1].endswith(' '), len(spans))
ok('step 72 prefix / rate / json', VS['prefix'] == '/lead-tune ' and man['steps'][72]['motionRate'] == 1.0 and voi['steps'][72]['voiceSync'] == VS and VS['words'] and sum('voiceSync' in s for s in man['steps']) == 1)
at = [w['atMs'] for w in VS['words']]
ref = at[-1] + 680
ok('step 72 timing', at == sorted(set(at)) and ref + 440 + 260 < man['motion']['settleMs'][72] < man['steps'][72]['defaultHoldMs'], 'REF %d SND %d REP %d settle %d hold %d' % (ref, ref + 440, ref + 700, man['motion']['settleMs'][72], man['steps'][72]['defaultHoldMs']))
ok('step 72 caption quotes the dictated line', man['steps'][72]['ko'] == '‘' + ' '.join(w['text'] for w in VS['words']) + '’')
drv = next(s for a, s in sk if "A2K('s06-just-ask-finale'" in s)
uses = re.findall(r'(?:VS|AT|wd|wdE|nw|spans)[.\w]*\s*(?:===?|<=?|>=?)\s*1[23]\b|\b1[23]\s*(?:===?|<=?|>=?)\s*(?:VS|AT|wd)|k\s*<=?\s*1[23]\b|/\s*13\b', drv)
ok('no hardcoded word count in the step 72 driver', not uses and 'VS.words.map' in drv and 'AT[AT.length-1]+680' in drv, uses)
fb = json.loads(re.search(r'return (\{"prefix":.*?\]\})', drv)[1])
ok('step 72 fallback == manifest', fb == VS)
arr = json.loads(re.search(r"A2K\('s06-just-ask-finale',(\[[\d,]+\])", drv)[1])
ok('driver settle array == manifest', arr == man['motion']['settleMs'][66:76])

pat = re.compile(r'^[가-힣 ,.?‘’“”]+$')
terms = re.compile('|'.join(map(re.escape, sorted(rdg['readings'], key=len, reverse=True))))
ok('spokenKo strict Hangul 76/76', all(pat.match(s['spokenKo']) and '\n' not in s['spokenKo'] for s in voi['steps']))
ok('spokenKo == ko + readings', all(terms.sub(lambda m: rdg['readings'][m[0]], s['ko']) == s['spokenKo'] for s in voi['steps']))
LEAK = {'email': r'[\w.+-]+@[\w-]+\.[a-z]{2,}', 'users path': '/User' + r's/|/home/\w', 'loopback': r'127\.0\.0\.1|local' + 'host', 'port': '2941' + '7', 'dc id': '(?i)dcin' + 'side|디' + '시',
        'key': r'(?i)\b(?:sk|ghp|gho|github_pat|xox[bp]|AIza|AKIA)[-_][\w-]{8,}|AIza[\w-]{20,}|AKIA\w{12,}|bearer\s+\w{12,}|api[_-]?key\s*[:=]', 'jwt': r'eyJ[\w-]{10,}\.', 'session': 'drag' + 'onish|cardiac' + 'bound|session' + '_key'}
hits = []
for f in sorted(D.rglob('*')):
    if f.is_file():
        for k, p in LEAK.items():
            hits += [(f.name, k, m[0][:60]) for m in re.finditer(p, rd(f))]
ok('leak scan', not hits, hits[:5])
ok('lang, no external refs', '<html lang="ko"' in ko and not re.search(r'(?:src|href)="https?:|url\(\s*["\']?https?:|@import', ko))
print('\nchapter  steps  koChars  spokenChars  syllables  speech(s)  hold(s)')
for c in voi['stats']['perChapter'] + [dict(voi['stats'], chapter='all')]:
    print('%-7s  %5d  %7d  %11d  %9d  %9.2f  %7.2f' % (c['chapter'], c['totalSteps'], c['totalCharsKo'], c['totalCharsSpokenKo'], c['totalSyllables'], c['estimatedTotalSpeakMs'] / 1000, c['totalHoldMs'] / 1000))
print()
for f in ['document.html', 'preview/index.html', 'voiceover-script.md', 'voiceover-script.json', 'narration-manifest.json', 'tts-readings.json']:
    print(f, (D / f).stat().st_size, sha(D / f))
print('\nRESULT', 'FAIL ' + ', '.join(fails) if fails else 'ALL PASS')
