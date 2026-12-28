"""Offline preflight. Only the exact spokenJa strings become inputs."""
from base import *
import unicodedata as ud
from collections import Counter

def audit():
    assert sha(D/"document.html")==SOURCE==sha(D/"preview/index.html")
    assert not B.exists() and not V.exists()
    doc=(D/"document.html").read_text()
    m=load(D/"narration-manifest.json")
    assert MANIFEST.findall(doc)==[mini(m)]
    s=script()
    assert sha(D/m["voiceoverScript"]["path"])==m["voiceoverScript"]["sha256"]
    assert m["voiceoverScript"]["structured"]=="voiceover-script.json"
    assert s["voice"]["languageCode"]=="ja" and s["voice"]["voiceName"]=="lily" and s["voice"]["speed"]==1
    rows=s["steps"]
    scene=m["scenes"][0]
    en=load(EN/"sync-manifest.json")["steps"]
    companion=load(D/"en-v3-ja-captions.json")["steps"]
    holds=HOLDS.findall(doc)
    assert len(rows)==len(holds)==len(m["steps"])==len(en)==len(companion)==76
    assert [r["index"] for r in companion]==list(range(76))
    assert len(s["stats"]["perChapter"])==8 and len(m["slots"])==6
    print("Verified deck, preview, embedded narration and script sources",SOURCE)
    for j,(r,h) in enumerate(zip(rows,holds)):
        assert r["step"]==r["index"]==j==en[j]["step"]
        assert len(r["spokenJa"])==r["spokenCharCount"]>0
        assert r["settleMs"]==m["motion"]["settleMs"][j]
        assert int(h[1])==r["localStep"] and int(h[2])==r["defaultHoldMs"]==m["steps"][j]["defaultHoldMs"]
        assert all(r[lang]==en[j][lang] for lang in ("en","ko"))
        for rr in (m["steps"][j],scene["beats"][j],scene["segments"][j]):
            assert all(rr[k]==r[k] for k in ("step","ja","en","ko","id"))
        assert r["ja"].count("Werkschaft")==r["spokenJa"].count(TAG)
    assert rows[72]["voiceSync"]==m["steps"][72]["voiceSync"]
    assert [p["text"] for p in rows[72]["voiceSync"]["words"]]==SPANS
    assert SPANS==re.findall(r'<span class="wd6">([^<]*)</span>',doc)
    assert "".join(SPANS)==rows[72]["spokenJa"]
    assert m["slots"][5]["settleMs"][6]==rows[72]["settleMs"]==5840
    counts=[]
    RAW.mkdir(exist_ok=True)
    QA.mkdir(exist_ok=True)
    for i,stat in enumerate(s["stats"]["perChapter"],1):
        chunk=group(i,rows)
        assert [r["step"] for r in chunk]==list(range(stat["firstStep"],stat["lastStep"]+1))
        assert all(r["chapter"]==stat["chapter"] for r in chunk)
        pl=payload(i,rows)
        line=pl["input"]
        assert len(line)==stat["totalCharsSpokenJa"]<=10000
        raw=line.casefold().count("werkschaft")
        latin=sum("LATIN" in ud.name(c,"") for c in line)
        digits=sum(c.isdigit() for c in line)
        symbols=sum(ud.category(c).startswith("S") for c in line)
        invalid=sorted(set(re.findall(r"[^ぁ-ゖァ-ヺー一-鿿々、。？・]",line)))
        assert not (raw or latin or digits or symbols or invalid),(i,invalid)
        assert ud.normalize("NFC",line)==line
        record=dict(chapter=stat["chapter"],id=cname(i),steps=[chunk[0]["step"],chunk[-1]["step"]],
                    characters=len(line),estimatedUsd=cost(len(line)),rawBrand=raw,latin=latin,
                    digits=digits,symbols=symbols,kanaBrand=line.count(TAG),
                    punctuation=dict(Counter(c for c in line if ud.category(c).startswith("P"))))
        counts.append(record)
        print(cname(i),record)
        plan=RAW/(cname(i)+".plan.json")
        if plan.exists():
            assert load(plan)==pl
        else:
            save(plan,pl,new=True)
    total=sum(x["characters"] for x in counts)
    assert total==s["stats"]["totalCharsSpokenJa"]
    result=dict(chapters=counts,characters=total,calls=8,estimatedUsd=cost(total),ratePerMillion=COST,
                maxCalls=CAP,maxEstimatedUsd=cost(total+(CAP-8)*max(x["characters"] for x in counts)),
                brandCount=sum(x["kanaBrand"] for x in counts),spans=SPANS)
    print({k:v for k,v in result.items() if k!="chapters"})
    if (HERE/"inputs.json").exists():
        baseline()
    else:
        save(HERE/"inputs.json",snapshot(),new=True)
    save(HERE/"preflight.json",result)

if __name__=="__main__":
    audit()
