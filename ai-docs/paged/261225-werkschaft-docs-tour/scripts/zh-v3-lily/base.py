"""Shared scratch-only defaults. No network or credentials on import."""
import os, sys, re, json, math, hashlib, subprocess as sp
from pathlib import Path
from decimal import Decimal

if not __debug__:
    raise RuntimeError("Safety checks require normal Python")
os.umask(0o077)
D = Path(__file__).resolve().parent
assert D.name == 'zh-v3-lily'
T = D.parents[1]
DECK, EN, V = T/'deck-zh-v3', T/'video-en-v3-daniel', T/'video-zh-v3-lily'
RAW, QA, MASTER, STAGE = D/'raw', D/'qa', D/'master', D/'lock'
API_CLOSED, GO = D/'api-done.json', D/'GO_API'
LOCKED = D/'locked-inputs.json'
FILES = ['document.html','preview/index.html','narration-manifest.json','voiceover-script.json']
BACKUP = DECK/'.backup-pre-tts'
DOC = '7b020b81c02052f959e279962831ac8590714a34f8d920be8c3c0f02a29cf9e5'
PINS = dict(zip(FILES+['voiceover-script.md','en-v3-zh-captions.json'], [
    DOC, DOC,
    '8b5d3be0aa6bf161261bab34c2d00fe9d234e5c86b1ef9d46514666140d6638c',
    'bcdb393f90d083b92786577f318db115d065eafb1272ce0906542c397d0fad68',
    '0603b3a4bc058ae83e6983f4abd8376a373b49897d825a1d2e8c817e47f30520',
    'ec85be763f96adc4d4cb74b6359ef2c8b312d19d6afae463c4a6561d1bb2f40a'
]))
EN_HASH = 'c86717902dd7dff1964a64f0ba07e24177e381044d8843d14fae99c90cff1790'
STARTS = [0,16,22,34,40,48,60,66,76]
SPANS = '文档的|审查|简化|一点，|再给我|看看|还有|什么|能调的。'.split('|')
WAV = 'voiceover-zh-v3-lily.wav'
AAC = 'voiceover-zh-v3-lily.m4a'
SYNC = 'sync-manifest.json'
MODEL = 'elevenlabs/eleven-v4'
LIMIT = 14
FPS, HZ, SPF = 30, 48000, 1600

def load(p):
    return Path(p).read_text(encoding='utf8')
def read(p):
    return json.loads(load(p))
def save(p, obj):
    p = Path(p)
    assert p.resolve().is_relative_to(D)
    p.parent.mkdir(parents=True,exist_ok=True)
    p.write_text(json.dumps(obj,indent=2,ensure_ascii=False,allow_nan=False)+'\n',encoding='utf8')
def sha(p):
    with Path(p).open('rb') as f:
        return hashlib.file_digest(f,'sha256').hexdigest()
def ff(*args,feed=None):
    return sp.check_output(['ffmpeg','-nostdin','-hide_banner','-loglevel','error','-xerror','-y',*args],input=feed)
def probe(p):
    return json.loads(sp.check_output(['ffprobe','-v','error','-show_streams','-of','json',p]))['streams']
def tag(i):
    return f'ch{i:02d}'
def parse(take):
    m=re.fullmatch(r'ch0([1-8])-t([1-7])',take)
    assert m,take
    return int(m[1]),int(m[2])
def original():
    assert all((DECK/f).resolve()==DECK/f and sha(DECK/f)==h for f,h in PINS.items())
    assert sha(EN/SYNC)==EN_HASH and not LOCKED.exists()
def require_lock():
    assert API_CLOSED.is_file() and not GO.exists() and load(D/'GO_LOCK').strip()=='GO_LOCK'
def step_range(i):
    return range(STARTS[i-1],STARTS[i])
def payload(i):
    return dict(model=MODEL,voice='lily',input=''.join(src[j]['tts'] for j in step_range(i)),
                response_format='mp3',timestamp_granularities=['character'],
                provider=dict(options=dict(elevenlabs=dict(language_code='zh'))))
def dollar(chars):
    return float(Decimal(chars)*Decimal(str(english['api']['usdPerThousandCharacters']))/1000)
def costs():
    calls = [(p.stem,int(load(p))) for p in sorted(RAW.glob('*.sent'))]
    assert len(calls)<=LIMIT and all(n==len(payload(parse(k)[0])['input']) for k,n in calls)
    total = sum(n for _,n in calls)
    return dict(provider='OpenRouter',model=MODEL,voice='lily',languageCode='zh',timestampGranularities=['character'],
                attempts=dict(calls),calls=len(calls),retries=len(calls)-len({parse(k)[0] for k,n in calls}),
                characters=total,usdPerThousandCharacters=english['api']['usdPerThousandCharacters'],estimatedUsd=dollar(total))
def verify_chars(i,chars):
    text=payload(i)['input']
    assert len(chars)==len(text) and [x['text'] for x in chars]==list(text)
    end=0
    for x in chars:
        assert end<=x['start']<=x['end'] and math.isfinite(x['end'])
        end=x['end']
def db(x):
    return round(20*math.log10(max(1e-10,x)),2)
def embedded(doc):
    return json.loads(re.search(r'id="mg-narration-manifest">(.*?)</script>',doc,re.S)[1])

# Always derive the schedule from the frozen inputs, including after locking.
root = BACKUP if LOCKED.exists() else DECK
script, man = read(root/FILES[3]),read(root/FILES[2])
src = script['steps']
english = read(EN/SYNC)
caps = read(DECK/'en-v3-zh-captions.json')
