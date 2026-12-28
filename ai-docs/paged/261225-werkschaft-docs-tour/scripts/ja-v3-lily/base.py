"""Local JA v3 workspace and invariant checks. No I/O outside the tour and this folder."""
import array
import hashlib
import json
import math
import os
from pathlib import Path
import re
import shutil
import subprocess as sp
import sys

if not __debug__:
    raise RuntimeError("Validation requires Python assertions")
os.umask(0o077)
HERE = Path(__file__).resolve().parent
assert HERE.name == "ja-v3-lily"
T = HERE.parents[1]
D = T / "deck-ja-v3"
B = D / ".backup-pre-tts"
EN = T / "video-en-v3-daniel"
V = T / "video-ja-v3-lily"
RAW, QA, STAGE, MASTER = (HERE / n for n in ("raw", "qa", "lock", "master"))
SYNC = MASTER / "sync-manifest.json"
WAV = "voiceover-ja-v3-lily.wav"
AAC = "voiceover-ja-v3-lily.m4a"
COMPANION = HERE / "en-v3-subtitles" / "werkschaft-tour-en-ja.vtt"
LOCKFILES = ("voiceover-script.json", "narration-manifest.json", "preview/index.html", "document.html")
SOURCE = "ce9085471d639021864ee60668f9efd8cae0b8b6b26d445e47f6525bc08d7b07"
CUTS = [0,16,22,34,40,48,60,66,76]
SPANS = "文書の|レビューは|軽めにして、|ほかに|調整できる|機能も|教えて。".split("|")
TAG = "ヴェルクシャフト"
FPS, HZ, SPF, LEAD = 30, 48000, 1600, 8000
CAP = 14
COST = 80
MODEL = "elevenlabs/eleven-v4"
MARK = HERE / "api-done.json"
MANIFEST = re.compile(r'^<script type="application/json" id="mg-narration-manifest">(.*?)</script>', re.M | re.S)
HOLDS = re.compile(r'(<i [^>]*?data-step-meta="(\d+)"[^>]*?data-hold-ms=")(\d+)(")')

def sha(p):
    with p.open("rb") as f:
        return hashlib.file_digest(f,"sha256").hexdigest()

def load(p):
    return json.loads(p.read_text(encoding="utf8"))

def dump(x):
    return json.dumps(x, ensure_ascii=False, indent=2, allow_nan=False) + "\n"

def mini(x):
    return json.dumps(x, ensure_ascii=False, separators=(",",":"), allow_nan=False)

def save(p,obj, *, new=False):
    p.parent.mkdir(exist_ok=True, parents=True)
    with p.open("x" if new else "w",encoding="utf8") as f:
        f.write(dump(obj))

def snapshot():
    paths = [D / f for f in (*LOCKFILES,"en-v3-ja-captions.json","voiceover-script.md")]
    paths += [EN / f for f in ("sync-manifest.json", "werkschaft-tour-en-en.vtt", "werkschaft-tour-en-ko.vtt","SHA256SUMS.txt")]
    assert all(p.resolve()==p for p in paths)
    return {str(p.relative_to(T)):sha(p) for p in paths}

def baseline():
    assert snapshot()==load(HERE/"inputs.json"),"Deck or caption sources changed"
    assert sha(D/"document.html")==sha(D/"preview/index.html")==SOURCE

def script():
    return load(D/"voiceover-script.json")

def group(i,rows):
    assert 1<=i<=8
    return rows[CUTS[i-1]:CUTS[i]]

def cname(i):
    assert 1<=i<=8
    return f"ch{i:02d}"

def take(i,t):
    assert 1<=t<=CAP
    return RAW/f"{cname(i)}-t{t}"

def cost(n):
    return round(n*COST/1_000_000,6)

def payload(i,rows):
    return dict(model=MODEL, voice="lily",
                input="".join(r["spokenJa"] for r in group(i,rows)),
                response_format="mp3", timestamp_granularities=["character"],
                provider=dict(options=dict(elevenlabs=dict(language_code="ja"))))

def ledger():
    return [load(p) for p in sorted(RAW.glob("request-??.json"))]

def api():
    calls=ledger()
    n=sum(c["characters"] for c in calls)
    assert len(calls)<=CAP
    return dict(provider="OpenRouter",model=MODEL,voice="lily",language_code="ja",
                timestamp_granularities=["character"],calls=len(calls),retries=max(0,len(calls)-8),
                characters=n,usdPerMillionCharacters=COST,estimatedUsd=cost(n))

def ff(*args,feed=None):
    return sp.check_output(["ffmpeg","-nostdin","-v","error","-y","-threads","1",*args],input=feed)

def probe(p):
    return json.loads(sp.check_output(["ffprobe","-v","error","-show_streams","-of","json",p]))["streams"]

def db(v):
    return round(20*math.log10(max(1e-10,v)),2)

def source_pcm(p):
    a=array.array("f",p.read_bytes())
    assert sys.byteorder=="little" and a.itemsize==4 and len(a)%2==0
    return a

def sample(seconds,n):
    return max(0,min(n,round(seconds*HZ)))

def ms(s):
    return round(s/48)

def frame_ms(f):
    return ms(f*SPF)

def go_lock():
    assert sys.argv[1:2]==["GO_LOCK"] and MARK.exists(),"Requires closed API phase and GO_LOCK"
    baseline()
    signed=load(MARK)
    assert signed["api"]==api()
    return signed

def katakana(text):
    return "".join(chr(ord(c)+96) if 'ぁ'<=c<='ゖ' else c for c in text)

def speech_input(i,t,text):
    spoken=text
    if (i==4 and t>=3) or (i==8 and t>=2):
        spoken=spoken.replace(TAG,"ヴェるくしゃふと")
    if i==7 and t>=2:
        for word in ("スモール","ミディアム","エクストララージ","ラージ","クロード","コーデックス","ジェミニ"):
            spoken=spoken.replace(word,"".join(chr(ord(c)-96) if "ァ"<=c<="ヶ" else c for c in word))
    if (i,t)==(7,3):
        spoken=text.replace(TAG,"ヴェるくしゃふと")
        for first,last in zip(("スモール","ミディアム","エクストララージ","ラージ","クロード","コーデックス","ジェミニ"),
                              ("すモール","ミディあむ","エクすとらラージ","らージ","くロード","こーでックス","ジェみに")):
            spoken=spoken.replace(first,last)
    if (i,t)==(8,3):
        spoken=spoken.replace("コミットグラフ","こみっとグラフ").replace("ウィキ","ウィき")
    assert len(spoken)==len(text) and katakana(spoken)==katakana(text)
    return spoken
