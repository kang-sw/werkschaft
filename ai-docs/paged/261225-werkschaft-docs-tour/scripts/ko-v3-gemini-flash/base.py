"""Pinned Korean v3 inputs, offline plan and shared sample/frame arithmetic."""
import hashlib, json, math, os, re, shutil, subprocess
from pathlib import Path

os.umask(0o077)
ROOT = Path(__file__).resolve().parent
TOUR = ROOT.parents[1]
DECK = TOUR / "deck-ko-v3"
BACKUP = DECK / ".backup-pre-tts"
OUTPUT = TOUR / "video-ko-v3-gemini-flash"
WORK = ROOT / "work"
MASTER = ROOT / "master"
TAKES = ROOT / "takes"
IDS = tuple(f"ch{i:02}" for i in range(1, 9))
STARTS = (0, 16, 22, 34, 40, 48, 60, 66, 76)
DOC = "5e637443c89a8062d4b3adf9f250fa671f68354f6c75732f83b11b0a9543356c"
PINS = {"document.html": DOC, "preview/index.html": DOC,
        "narration-manifest.json": "67fbb51a0943cf0736bd0b0d12a8b3a5477ed2b77a98020daf00f3614c7c1555",
        "voiceover-script.json": "12f34f88624c7e38c1d4fa1ca989e21eb29a8c1d9fe0b8396e8173723b476645"}
MD = "d8476b6d54533b87a0e90c41d65af79ed14ecf961181aa3c9a265f9db3729ccc"
READ = "7249c74d7d41ece62189ed99e9b1d1726674dfb32be20f1fe02404fe3596df53"
EN = "ead6bf467ed98cf55db8a0f8e5c780cbe5a6993da96ac80dc0e89c82dafd00d8"
EN_SRT = "d6a2cad2bbbc587026835b57a42ea11b5aeb75e9033dafd4319473da7012596f"
MODEL = "google/gemini-3.8-flash-tts"
VOICE = "Aoede"
STYLE = "차분하고 또렷한 한국어 여성 내레이션으로 원문만 자연스러운 속도로 읽어 주세요."
RATE, HZ, FPS, SPF = 24000, 48000, 30, 1600
LIMIT_CALLS = 14
ALLOWED = re.compile(r"^[가-힣 ,.?‘’“”]+$")
LEAK = re.compile(r"(?i)디시|디씨|세션 키|인증 토큰|비밀 키|로컬호스트|오픈라우터|내레이션으로|읽어 주세요")
EMBED = re.compile(r'(?m)^<script type="application/json" id="mg-narration-manifest">(.*?)</script>', re.S)
WAV = "voiceover-ko-v3-gemini-flash.wav"
AAC = "voiceover-ko-v3-gemini-flash.m4a"
SUBS = "werkschaft-tour-ko-"
SYNC = "sync-manifest.json"


def require(cond, message):
    if not cond:
        raise ValueError(message)


def sha(data):
    return hashlib.sha256(data).hexdigest()


def digest(path):
    with path.open("rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()


def pinned(path, expected):
    require(not path.is_symlink(), "Unexpected link " + path.name)
    data = path.read_bytes()
    require(sha(data) == expected, "Input changed " + path.name)
    return data


def load(path):
    return json.loads(path.read_bytes())


def encoded(obj):
    return (json.dumps(obj, ensure_ascii=False, indent=2, allow_nan=False) + "\n").encode()


def save(path, obj):
    path.parent.mkdir(parents=True, exist_ok=True)
    require(not path.is_symlink(), "Refuse symlink")
    path.write_bytes(encoded(obj))


def mini(obj):
    return json.dumps(obj, ensure_ascii=False, separators=(",", ":"), allow_nan=False)


def run(*cmd, data=None):
    return subprocess.run(cmd, input=data, check=True, capture_output=True, cwd=ROOT,
                          env={"PATH": os.environ["PATH"], "LC_ALL": "C", "TMPDIR": str(ROOT)})


def ff(*args, data=None):
    p = run("ffmpeg", "-nostdin", "-hide_banner", "-nostats", "-v", "error", "-xerror",
            "-threads", "1", "-filter_threads", "1", "-y", *args, data=data)
    require(not p.stderr.strip(), "FFmpeg audio error")
    return p.stdout


def probe(path):
    p = run("ffprobe", "-v", "error", "-show_streams", "-of", "json", path)
    require(not p.stderr.strip(), "ffprobe audio error")
    streams = json.loads(p.stdout)["streams"]
    require(len(streams) == 1 and streams[0]["codec_type"] == "audio", "Audio only")
    return streams[0]


def syllables(text):
    return len(re.findall("[가-힣]", text))


def validate_text(text):
    require(ALLOWED.fullmatch(text) and syllables(text) and text == text.strip()
            and not re.search("[a-zA-Z0-9]", text), "Invalid spoken text")


def payload(text):
    validate_text(text)
    validate_text(STYLE)
    require(not LEAK.search(text), "Unexpected non-script content")
    body = dict(model=MODEL, voice=VOICE, input=text, response_format="wav", instructions=STYLE)
    return json.dumps(body, ensure_ascii=False).encode()


def estimate(chars, seconds):
    # Half-microdollar units. Same assumptions as the approved Korean v2 QA.
    return (chars + len(STYLE) + 18 * math.ceil(seconds * 25)) / 2_000_000


def inputs(directory=DECK):
    require(not directory.is_symlink() and not (directory / "preview").is_symlink(), "Deck path")
    orig = {p: pinned(directory / p, h) for p, h in PINS.items()}
    doc = orig["document.html"].decode()
    m = json.loads(orig["narration-manifest.json"])
    v = json.loads(orig["voiceover-script.json"])
    rd = json.loads(pinned(DECK / "tts-readings.json", READ))
    md = pinned(DECK / "voiceover-script.md", MD).decode()
    en = json.loads(pinned(TOUR / "voiceover-script.json", EN))["steps"]
    require(EMBED.findall(doc) == [mini(m)] and orig["document.html"] == orig["preview/index.html"], "Embedded JSON")
    require(rd["allowedSpokenPattern"] == ALLOWED.pattern and len(STYLE) == 44 and
            rd["tts"] == dict(model=MODEL, voice=VOICE, responseFormat="wav", instructions=STYLE), "TTS configuration")
    require(m["voiceoverScript"]["jsonSha256"] == PINS["voiceover-script.json"] and
            m["voiceoverScript"]["sha256"] == v["voiceoverScript"]["sha256"] == rd["voiceoverScriptSha256"] == MD,
            "Narration lineage")
    scene = m["scenes"][0]
    require(len(scene["chapters"]) == len(v["chapters"]) == 8 and
            len(scene["beats"]) == len(scene["segments"]) == len(v["steps"]) == len(m["steps"]) == len(en) == 76,
            "Deck coverage")
    words = v["steps"][72]["voiceSync"]
    spans = re.findall(r'<span class="wd6">([^<]+)</span>', doc)
    require(len(spans) == 11 and words == m["steps"][72]["voiceSync"] and words["prefix"] == "/lead-tune " and
            [t.strip() for t in spans] == [w["text"] for w in words["words"]] and
            "‘" + "".join(spans) + "’" == v["steps"][72]["spokenKo"] and
            doc.count("return " + mini(words) + ";") == 1, "Step 72 words/fallback")
    terms = re.compile("|".join(map(re.escape, sorted(rd["readings"], key=len, reverse=True))))
    used = {k: [] for k in rd["readings"]}
    for i, s in enumerate(v["steps"]):
        r = m["steps"][i]
        require(s["step"] == s["index"] == i and all(s[k] == r[k] for k in
                ("step", "id", "ko", "en", "chapter", "localStep", "defaultHoldMs", "deliveryNote")) and
                en[i]["en"] == s["en"] and s["settleMs"] == m["motion"]["settleMs"][i] and
                f"| {i} | {s['chapter']}:{s['localStep']} | {s['defaultHoldMs']} | {s['ko']} |" in md,
                f"Step parity {i}")
        for f in ("beats", "segments"):
            require(all(scene[f][i][k] == s[k] for k in ("step", "ko", "en", "id")), f"{f} parity {i}")
        validate_text(s["spokenKo"])
        require(terms.sub(lambda match: rd["readings"][match[0]], s["ko"]) == s["spokenKo"]
                and syllables(s["spokenKo"]) == s["syllables"], f"Reading {i}")
        for k in set(terms.findall(s["ko"])):
            used[k].append(i)
    require(used == rd["usedInSteps"] and all(used.values()), "Pronunciation coverage")
    return doc, m, v


def plan(v):
    chapters = {}
    for i, cid in enumerate(IDS):
        a, b = STARTS[i:i+2]
        c = v["chapters"][i]
        stats = v["stats"]["perChapter"][i]
        rows = v["steps"][a:b]
        require([a, b-1] == [c["firstStep"], c["lastStep"]] and
                all(s["chapter"] == c["id"] for s in rows), "Chapter boundaries")
        text = " ".join(s["spokenKo"] for s in rows)
        body = payload(text)
        n = syllables(text)
        require(n == stats["totalSyllables"] and len(text) == stats["totalCharsSpokenKo"] + b-a-1,
                "Chapter characters")
        secs = n / v["voice"]["syllablesPerSecond"]
        chapters[cid] = dict(id=cid, chapter=c["id"], firstStep=a, lastStep=b-1, input=text,
                             characters=len(text), syllables=n, requestSha256=sha(body),
                             estimatedSeconds=secs, estimatedUsd=estimate(len(text), secs))
    return chapters


def dry():
    _, m, v = inputs()
    require(not BACKUP.exists() and not OUTPUT.exists(), "Pre-TTS targets already exist")
    require(all(shutil.which(t) for t in ("node", "ffmpeg", "ffprobe")), "Missing tool")
    jobs = plan(v)
    for c, rng in zip(jobs.values(), m["scenes"][0]["chapters"], strict=True):
        require([c["firstStep"], c["lastStep"]] == rng["range"] and c["chapter"] == rng["id"], "Range")
        print(c["id"], c["chapter"], c["firstStep"], c["lastStep"], c["characters"], c["syllables"],
              f"{c['estimatedSeconds']:.3f}s", f"USD {c['estimatedUsd']:.7f}")
    totals = {k: sum(c[k] for c in jobs.values()) for k in ("characters", "syllables", "estimatedSeconds", "estimatedUsd")}
    totals.update(estimatedUsd=round(totals["estimatedUsd"], 7), instructions=len(STYLE)*8, inputTokens=totals["characters"]+len(STYLE)*8,
                  outputTokens=sum(math.ceil(25*c["estimatedSeconds"]) for c in jobs.values()))
    print(totals)
    print("PASS 76 readings, 8 continuous Hangul payloads, 11 dictation spans, 0 Latin/digits/leaks")
    save(ROOT / "plan.json", dict(source=PINS, model=MODEL, voice=VOICE, instructions=STYLE, totals=totals, chapters=jobs))
    return jobs


if __name__ == "__main__":
    dry()
