"""Stage and verify the timing lock in scratch. Only publish.py installs it."""
import sys
from pathlib import Path
sys.path.insert(0, str(Path(__file__).resolve().parent))
from base import *
from timing import frame_ms
from align import clearance

LOCK = ROOT / "lock"
SCRIPTS = re.compile(r'<script\b([^>]*)>(.*?)</script>', re.S)
HOLD = re.compile(r'data-hold-ms="(\d+)"')


def check_scripts(doc, manifest):
    # Match whole script elements, excluding the example start tag in a JS comment.
    count, data = 0, []
    for attr, body in SCRIPTS.findall(doc[doc.index("<body>"):]):
        if "application/json" in attr:
            data.append(json.loads(body))
        else:
            require("src=" not in attr, "Unexpected remote script")
            p = run("node","--check","-",data=body.encode())
            require(not p.stderr.strip(), "Node syntax warning")
            count += 1
    require(count == 21 and data == [manifest], "Script/manifest count")
    print("node --check", count, "scripts, 1 parsed embedded JSON")


def verify(files, z, node=True):
    require(set(files)==set(PINS) and files["document.html"]==files["preview/index.html"], "Preview differs")
    doc = files["document.html"].decode()
    m = json.loads(files["narration-manifest.json"])
    v = json.loads(files["voiceover-script.json"])
    require(EMBED.findall(doc)==[mini(m)] and m["voiceoverScript"]["jsonSha256"]==sha(files["voiceover-script.json"])
            and m["voiceoverScript"]["sha256"]==v["voiceoverScript"]["sha256"]==MD, "Locked JSON lineage")
    require(len(m["steps"])==len(v["steps"])==len(z["steps"])==76, "Step count")
    holds = [int(x) for x in HOLD.findall(doc)]
    require(len(holds)==76 and sum(holds)==m["totalMs"]==v["stats"]["totalHoldMs"]==
            sum(s["totalMs"] for s in m["slots"])==frame_ms(z["totalFrames"]), "Timeline duration")
    for i, s in enumerate(z["steps"]):
        a = frame_ms(s["startFrame"])
        b = frame_ms(s["endFrame"])
        require(s["step"]==i and s["motionRate"]>=1.0 and
                (s["frameCount"]-1)*SPF*s["motionRate"] >= s["visualSettleMs"]*48 and
                m["motion"]["settleMs"][i]==s["visualSettleMs"]==v["steps"][i]["settleMs"] and
                b-a==holds[i]==m["steps"][i]["defaultHoldMs"]==v["steps"][i]["defaultHoldMs"], f"Hold {i}")
        for row in (m["steps"][i], v["steps"][i]):
            require(all(row[k]==s[k] for k in ("step","chapter","localStep","ko","en","startFrame","endFrame",
                                              "speechStartMs","speechEndMs","motionRate")) and row["startMs"]==a,
                    f"Step parity {i}")
        for group in ("beats","segments"):
            data = m["scenes"][0][group][i]
            require(data["startMs"]==a and data["durationMs"]==b-a and
                    all(data[k]==s[k] for k in ("step","ko","en")), f"{group} parity {i}")
    for c in v["stats"]["perChapter"]:
        require(c["totalHoldMs"]==sum(holds[c["firstStep"]:c["lastStep"]+1]), "Chapter duration")
    for slot in m["slots"]:
        section = slice(slot["startStep"],slot["endStep"]+1)
        require(slot["totalMs"]==sum(holds[section]) and slot["settleMs"]==m["motion"]["settleMs"][section], "Slot")
    s = z["steps"][72]
    vs = s["voiceSync"]
    words = vs["words"]
    require(s["motionRate"]==1 and holds[72]>=s["visualSettleMs"]+400 and vs==m["steps"][72]["voiceSync"]==v["steps"][72]["voiceSync"] and len(words)==11 and
            doc.count("return "+mini(vs)+";")==1 and
            [w["text"] for w in words]==[t.strip() for t in re.findall(r'<span class="wd6">([^<]+)</span>',doc)]
            and "REF=AT[AT.length-1]+680,SND=REF+440,REP=SND+260" in doc and
            s["refineMs"]==words[-1]["atMs"]+680 and s["sendMs"]==s["refineMs"]+440 and
            s["replyMs"]==s["sendMs"]+260 and s["visualSettleMs"]==s["replyMs"]+800 and
            doc.count("A2K('s06-just-ask-finale',"+mini(m["slots"][5]["settleMs"])+")")==1, "Step 72 driver")
    if node:
        check_scripts(doc, m)


def render(doc, m, v, z):
    old = mini(m)
    fallback = mini(m["steps"][72]["voiceSync"])
    driver = "A2K('s06-just-ask-finale',"
    old_driver = driver+mini(m["slots"][5]["settleMs"])+")"
    holds = []
    for i, s in enumerate(z["steps"]):
        a, b = frame_ms(s["startFrame"]), frame_ms(s["endFrame"])
        require(a==sum(holds) and b>a, "Noncontiguous frame schedule")
        holds.append(b-a)
        for row in (m["steps"][i], v["steps"][i]):
            require(all(row[k]==s[k] for k in ("step","ko","en","chapter","localStep")), "Source step mismatch")
            row.update(startMs=a, defaultHoldMs=b-a, settleMs=s["visualSettleMs"],
                       **{k:s[k] for k in ("startFrame","endFrame","frameCount","speechStartMs","speechEndMs","motionRate")})
            if i==72:
                row.update({k:s[k] for k in ("voiceSync","refineMs","sendMs","replyMs")})
        m["motion"]["settleMs"][i] = s["visualSettleMs"]
        for group in ("beats","segments"):
            m["scenes"][0][group][i].update(startMs=a,durationMs=b-a)
    v["stats"]["totalHoldMs"] = m["totalMs"] = sum(holds)
    for c in v["stats"]["perChapter"]:
        c["totalHoldMs"] = sum(holds[c["firstStep"]:c["lastStep"]+1])
    for slot in m["slots"]:
        section = slice(slot["startStep"],slot["endStep"]+1)
        slot.update(totalMs=sum(holds[section]),settleMs=m["motion"]["settleMs"][section])
    for obj in (m,v):
        obj.update(fps=FPS,totalFrames=z["totalFrames"])
    m["note"] = m["note"].split("defaultHoldMs")[0] + (
        "defaultHoldMs는 한국어 녹음에 맞춰 초당 삼십 프레임 기준으로 계산했습니다. "
        "72단계의 voiceSync에는 실제 음성에서 측정한 어절별 시작 시각을 담았습니다.")
    voice = encoded(v)
    m["voiceoverScript"]["jsonSha256"] = sha(voice)
    for before, after in ((old,mini(m)), ("return "+fallback+";", "return "+mini(z["steps"][72]["voiceSync"])+";"),
                          (old_driver,driver+mini(m["slots"][5]["settleMs"])+")")):
        require(doc.count(before)==1, "Replacement must be unique")
        doc = doc.replace(before, after)
    it = iter(holds)
    html = HOLD.sub(lambda _:f'data-hold-ms="{next(it)}"',doc).encode()
    return {"document.html":html,"preview/index.html":html,"narration-manifest.json":encoded(m),"voiceover-script.json":voice}


def stage():
    clearance()
    z = load(WORK/"timing.json")
    files = render(*inputs(), z)
    verify(files, z)
    for f, data in files.items():
        (LOCK/f).parent.mkdir(parents=True, exist_ok=True)
        (LOCK/f).write_bytes(data)
    z.update(documentSha256=sha(files["document.html"]), manifestSha256=sha(files["narration-manifest.json"]),
             scriptSha256=sha(files["voiceover-script.json"]))
    save(WORK/"locked.json",z)
    print("Staged",z["documentSha256"])


def install(z):
    clearance()
    inputs()
    files = {p:(LOCK/p).read_bytes() for p in PINS}
    verify(files,z)
    require(sha(files["document.html"])==z["documentSha256"] and sha(files["voiceover-script.json"])==z["scriptSha256"]
            and sha(files["narration-manifest.json"])==z["manifestSha256"], "Stale lock")
    require(not BACKUP.is_symlink() and not (BACKUP/"preview").is_symlink(), "Unsafe backup")
    # Every original must be copied and verified before the first replacement.
    for p, h in PINS.items():
        orig = pinned(DECK/p,h)
        b = BACKUP/p
        b.parent.mkdir(parents=True,exist_ok=True)
        if not b.exists():
            with b.open("xb") as f:
                f.write(orig)
        pinned(b,h)
    inputs(BACKUP)
    replaced = []
    try:
        for i, (p, data) in enumerate(files.items()):
            pinned(DECK/p, PINS[p])
            temp = ROOT/f"install-{i}.tmp"
            temp.write_bytes(data)
            temp.chmod((DECK/p).stat().st_mode & 0o777)
            temp.replace(DECK/p)
            replaced.append(p)
        verify({p:(DECK/p).read_bytes() for p in PINS},z,node=False)
    except BaseException:
        for p in replaced:
            if digest(DECK/p)==sha(files[p]):
                tmp = ROOT/"restore.tmp"
                tmp.write_bytes(pinned(BACKUP/p,PINS[p]))
                tmp.chmod((DECK/p).stat().st_mode & 0o777)
                tmp.replace(DECK/p)
        raise


if __name__=="__main__":
    stage()
