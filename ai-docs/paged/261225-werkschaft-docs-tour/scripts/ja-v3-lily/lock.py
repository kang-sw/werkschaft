"""Prepare an offline lock in scratch. Only publish.py can install it."""
from base import *
from copy import deepcopy

SIX="A2K('s06-just-ask-finale',"
FALLBACK=re.compile(r"return \{prefix:'/lead-tune ',words:\[\]\.map\.call\(document\.querySelectorAll\('#s06-just-ask-finale \.wd6'\),function\(e,i\)\{return \{text:e\.textContent,atMs:190\+i\*520\};\}\)\};")

def build(z):
    doc=(D/"document.html").read_text()
    m=load(D/"narration-manifest.json")
    s=script()
    before=mini(m)
    original=mini(m["slots"][5]["settleMs"])
    steps=z["steps"]
    scene=m["scenes"][0]
    assert len(steps)==76 and steps[0]["startFrame"]==0 and steps[-1]["endFrame"]==z["totalFrames"]
    for j,row in enumerate(steps):
        assert row["step"]==j and row["motionRate"]>=1.0 and (j!=72 or row["motionRate"]==1.0)
        if j:
            assert steps[j-1]["endFrame"]==row["startFrame"]
        a,b=frame_ms(row["startFrame"]),frame_ms(row["endFrame"])
        assert b>a and row["frameCount"]==row["endFrame"]-row["startFrame"]
        for target in (s["steps"][j],m["steps"][j]):
            assert target["step"]==j and target["defaultHoldMs"]==row["nominalHoldMs"]
            target.update(motionRate=row["motionRate"],startMs=a,defaultHoldMs=b-a,startFrame=row["startFrame"],endFrame=row["endFrame"])
        for key in ("beats","segments"):
            x=scene[key][j]
            assert x["step"]==j
            x.update(startMs=a,durationMs=b-a)
    x=steps[72]
    sync=deepcopy(x["voiceSync"])
    assert [w["text"] for w in sync["words"]]==SPANS and sync["prefix"]=="/lead-tune "
    assert x["refineMs"]==sync["words"][-1]["atMs"]+680
    assert x["sendMs"]==x["refineMs"]+440 and x["replyMs"]==x["sendMs"]+260
    settle=x["replyMs"]+800
    assert settle==x["visualSettleMs"] and x["videoHoldMs"]-settle>=400
    for target in (s["steps"][72],m["steps"][72]):
        target.update(voiceSync=sync,motionRate=1.0)
    s["steps"][72]["settleMs"]=m["motion"]["settleMs"][72]=m["slots"][5]["settleMs"][6]=settle
    def total(lo,hi):
        return sum(r["defaultHoldMs"] for r in s["steps"][lo:hi+1])
    for slot in m["slots"]:
        slot["totalMs"]=total(slot["startStep"],slot["endStep"])
    for group in s["stats"]["perChapter"]:
        group["totalHoldMs"]=total(group["firstStep"],group["lastStep"])
    m["totalMs"]=s["stats"]["totalHoldMs"]=total(0,75)
    assert m["totalMs"]==frame_ms(z["totalFrames"])==sum(slot["totalMs"] for slot in m["slots"])
    old="表示時間は英語版 v3 と共通の仮の値で、収録後に実測値へ置き換えます。"
    assert old in m["note"]
    m["note"]=m["note"].replace(old,"表示時間は日本語の収録音声に合わせ、毎秒30フレームの境界から算出しました。")
    # The legacy sha256 field identifies the untouched Markdown, not the structured script.
    assert m["voiceoverScript"]["sha256"]==sha(D/"voiceover-script.md")
    m["voiceoverScript"]["structuredSha256"]=hashlib.sha256(dump(s).encode()).hexdigest()
    assert doc.count(before)==doc.count(SIX+original)==1
    doc=doc.replace(before,mini(m)).replace(SIX+original,SIX+mini(m["slots"][5]["settleMs"]))
    doc,count=FALLBACK.subn(lambda _: "return "+mini(sync)+";",doc)
    assert count==1
    rows=iter(s["steps"])
    def hold(match):
        r=next(rows)
        assert int(match[2])==r["localStep"] and int(match[3])==steps[r["step"]]["nominalHoldMs"]
        return match[1]+str(r["defaultHoldMs"])+match[4]
    doc,count=HOLDS.subn(hold,doc)
    assert count==76
    return doc,m,s

def check(doc,m,s,z,*,syntax):
    assert MANIFEST.findall(doc)==[mini(m)]
    assert json.loads(MANIFEST.search(doc)[1])==m
    assert m["voiceoverScript"]["structuredSha256"]==hashlib.sha256(dump(s).encode()).hexdigest()
    assert "REF=AT[AT.length-1]+680,SND=REF+440,REP=SND+260" in doc
    assert SIX+mini(m["slots"][5]["settleMs"])+")" in doc
    assert "return "+mini(z["steps"][72]["voiceSync"])+";" in doc
    holds=HOLDS.findall(doc)
    assert len(holds)==76
    scene=m["scenes"][0]
    for j,(r,t) in enumerate(zip(s["steps"],z["steps"])):
        q=m["steps"][j]
        a,b=frame_ms(t["startFrame"]),frame_ms(t["endFrame"])
        assert int(holds[j][2])==r["defaultHoldMs"]==q["defaultHoldMs"]==b-a
        assert r["startMs"]==q["startMs"]==a
        assert r["motionRate"]==q["motionRate"]==t["motionRate"]
        assert r["settleMs"]==m["motion"]["settleMs"][j]==t["visualSettleMs"]
        assert all(r[lang]==q[lang]==t[lang] for lang in ("ja","en","ko"))
        for arr in ("beats","segments"):
            beat=scene[arr][j]
            assert beat["startMs"]==a and beat["durationMs"]==b-a
    assert m["slots"][5]["settleMs"][6]==s["steps"][72]["settleMs"]
    assert m["steps"][72]["voiceSync"]==s["steps"][72]["voiceSync"]==z["steps"][72]["voiceSync"]
    scripts=re.findall(r"<script([^>]*)>(.*?)</script>",doc,re.S)
    assert len(scripts)==22
    for attrs,body in scripts:
        if "application/json" in attrs:
            assert json.loads(body)==m
        elif syntax:
            sp.run(["node","--check","-"],input=body,text=True,check=True)
    return len(scripts)-1

def stage():
    go_lock()
    z=load(SYNC)
    doc,m,s=build(z)
    STAGE.mkdir(exist_ok=True)
    save(STAGE/LOCKFILES[0],s)
    save(STAGE/LOCKFILES[1],m)
    for f in LOCKFILES[2:]:
        (STAGE/f).parent.mkdir(exist_ok=True)
        (STAGE/f).write_text(doc)
    count=check((STAGE/LOCKFILES[3]).read_text(),load(STAGE/LOCKFILES[1]),load(STAGE/LOCKFILES[0]),z,syntax=True)
    assert sha(STAGE/LOCKFILES[2])==sha(STAGE/LOCKFILES[3])
    z.update(documentSha256=sha(STAGE/LOCKFILES[3]),voiceoverScriptSha256=sha(STAGE/LOCKFILES[0]),
             narrationManifestSha256=sha(STAGE/LOCKFILES[1]))
    save(SYNC,z)
    print("Staged",count,"valid JS scripts + embedded JSON",z["documentSha256"],m["totalMs"])

if __name__=="__main__":
    stage()
