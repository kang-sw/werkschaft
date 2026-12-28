"""Caption boundaries shared with the waveform analysis. No inherited EN times."""
import sys
from pathlib import Path
sys.path.insert(0, str(Path(__file__).resolve().parent))
from base import *

# Phrase starts in print Korean corresponding to the splits of the EN v3 captions.
SPLIT = {10:["따질 게"], 11:["입력이 열"], 25:["둘의 요금"], 33:["똑같은 일을"],
         34:["일에 맞는"], 35:["모델을 골라도"], 36:["지침과 맥락을"], 37:["손으로 챙기는"],
         39:["Werkschaft입니다."], 46:["독립 검증까지"], 49:["카드는 딱"],
         51:["리드가 도끼"], 52:["리드는 이유를"], 53:["오늘은 바나나로"],
         54:["‘바나나 올린"], 56:["그사이에도 리드는"], 57:["로그 800줄을"],
         58:["답할 질문과", "바로 옆에"], 60:["small, medium"], 62:["몇 주마다"],
         65:["35일간 토큰", "캐시 적중률은"], 73:["후속 작업도"]}
MERGE = {1:0, 3:2, 4:2, 6:5, 18:17, 42:41, 43:41}
WRAPS = {17:"꼭", 23:"상상도", 36:"금세", 38:"달려", 44:"평소", 24:"‘OK’", 32:"저라면", 34:"지침은", 35:"직접", 46:"리드가", 49:"오해 없이",
         50:"이렇게", 51:"전기톱을", 52:"답을", 58:"주제별로", 60:"플레이북은",
         61:"Claude,", 62:"버그를", 63:"모든", 64:"한도", 65:"Werkschaft를", 71:"그냥",
         72:"또", 75:"로컬"}


def wrap(i, text):
    if len(text) <= 26:
        return text
    choices = []
    for m in re.finditer(" ", text):
        a, b = text[:m.start()], text[m.end():]
        if max(len(a), len(b)) > 34:
            continue
        score = abs(len(a)-len(b))
        if a[-1] in ".,?!’":
            score -= 9
        if b.split()[0] == WRAPS.get(i):
            score -= 32
        if b.split()[0] in ("수", "걸", "게", "건", "일", "더", "개,"):
            score += 20
        choices.append((score, a + "\n" + b))
    require(choices, f"Line break for {i}")
    return min(choices)[1]


def template(v):
    en = pinned(TOUR / "video-en-v3-daniel/werkschaft-tour-en-en.srt", EN_SRT).decode()
    captions = [block.split("\n", 2)[2] for block in en.strip().split("\n\n")]
    require(len(captions) == 93, "EN caption count")
    rd = json.loads(pinned(DECK / "tts-readings.json", READ))["readings"]
    terms = re.compile("|".join(map(re.escape, sorted(rd, key=len, reverse=True))))
    groups = {}
    units = []
    for i, r in enumerate(v["steps"]):
        ko = r["ko"]
        at = [0] + [ko.index(" "+k)+1 for k in SPLIT.get(i, [])] + [len(ko)]
        pieces = [ko[a:b].strip() for a,b in zip(at, at[1:])]
        require(" ".join(pieces) == ko, f"KO segmentation {i}")
        spoken = []
        for n, t in enumerate(pieces, 1):
            phrase = terms.sub(lambda m: rd[m[0]], t)
            spoken.append(phrase)
            group = f"s{MERGE.get(i,i):02}.{n}"
            if group not in groups:
                groups[group] = {"en":captions.pop(0), "ko":"", "keys":[], "step":MERGE.get(i,i)}
            g = groups[group]
            g["ko"] = (g["ko"]+" "+t).strip()
            atoms = [w["text"] for w in r["voiceSync"]["words"]] if i == 72 else [phrase]
            for j, a in enumerate(atoms, 1):
                key = f"s{i:02}.{j if i == 72 else n}"
                units.append(dict(step=i, key=key, spokenKo=a, syllables=syllables(a)))
                g["keys"].append(key)
        require(" ".join(spoken) == r["spokenKo"], f"Spoken phrase mismatch {i}")
    require(not captions and len(units) == len({u["key"] for u in units}), "Subtitle coverage")
    for g in groups.values():
        g["ko"] = wrap(g["step"], g["ko"])
    for lang in ("en", "ko"):
        for i in {g["step"] for g in groups.values()}:
            actual = " ".join(g[lang].replace("\n", " ") for g in groups.values() if g["step"]==i)
            expect = " ".join(r[lang] for j,r in enumerate(v["steps"]) if MERGE.get(j,j)==i)
            require(actual==expect, f"{lang} caption grouping {i}")
        require(all(len(g[lang].splitlines())<=2 and max(map(len,g[lang].splitlines()))<=42
                    for g in groups.values()), "Subtitle overflow")
    return units, list(groups.values())


def stamp(ms, sep):
    s, msec = divmod(ms, 1000)
    return f"{s//3600:02}:{s//60%60:02}:{s%60:02}{sep}{msec:03}"


def render(v, marks, end):
    _, groups = template(v)
    tracks, files = [], {}
    for lang, code in (("ko","kor"), ("en","eng")):
        srt, vtt, prev = [], ["WEBVTT\n\n"], 0
        for i, g in enumerate(groups, 1):
            a = marks[g["keys"][0]]["startMs"]
            b = marks[g["keys"][-1]]["endMs"]
            require(prev <= a < b <= end, f"Caption overlap {i}")
            prev = b
            srt.append(f"{i}\n{stamp(a, ',')} --> {stamp(b, ',')}\n{g[lang]}\n\n")
            vtt.append(f"{stamp(a, '.')} --> {stamp(b, '.')}\n{g[lang]}\n\n")
        files[SUBS+lang+".srt"] = "".join(srt).encode()
        files[SUBS+lang+".vtt"] = "".join(vtt).encode()
        tracks.append(dict(language=code, default=lang=="ko", cues=len(srt),
                           srt=SUBS+lang+".srt", vtt=SUBS+lang+".vtt"))
    return tracks, files


if __name__ == "__main__":
    units, groups = template(inputs()[2])
    print(len(units), "alignment units", len(groups), "bilingual cues")
    for g in groups:
        print(g["step"], g["ko"].replace("\n", " / "))
