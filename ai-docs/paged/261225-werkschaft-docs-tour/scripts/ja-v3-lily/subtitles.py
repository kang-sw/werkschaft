"""Time the approved captions to the selected read. Keep English and Korean line breaks."""
from base import *
from unicodedata import east_asian_width

# Spoken Japanese anchors at the breaks in the approved English VTT.
E_BREAKS={
    10:["情報が"],11:["入力が"],25:["しかも"],33:["まったく"],34:["仕事に"],
    35:["モデル選び"],36:["すべての"],37:["手作業の"],39:["ヴェルクシャフト"],
    46:["独立した"],49:["リードが"],51:["リードは"],52:["リードは"],53:["今日は"],
    54:["バナナを"],56:["その間も"],57:["八百行"],58:["未回答","その横で"],
    60:["すもおる"],62:["数週間"],65:["三十五日間","キャッシュヒット率"],73:["フォローアップ"]
}
MERGED={0:1,2:4,5:6,17:18,41:43}
# Display/spoken anchors may differ where numbers or names were expanded.
J_BREAKS={
    **E_BREAKS,24:["そんな簡単な"],39:[("Werkschaft",TAG)],50:["すでに"],54:[("「バナナを","バナナを")],
    57:[("800行","八百行")],60:[("small","すもおる"),"モデル名"],61:[("Claude","クロード")],
    62:["数週間",("利用枠","りようわく")],64:["キャッシュヒット率"],65:[("35日間","三十五日間"),"キャッシュヒット率"],
    71:["聞いてみて"],73:["決まった"],75:["ローカルファースト"]
}

def source(lang):
    vtt=(EN/f"werkschaft-tour-en-{lang}.vtt").read_text()
    return ["\n".join(block.splitlines()[1:]) for block in vtt.strip().split("\n\n")[1:]]

def width(s):
    return sum(2 if east_asian_width(c) in "WF" else 1 for c in s)

def wrap(s,limit=42):
    if width(s)<=limit:
        return s
    # Keep the question ending, negative constructions and noun phrases together.
    if s.startswith("四つの等級を覚えていますか？ プレイブック"):
        return s.replace("？ ","？\n")
    for prefix in ("だから、忘れてはいけないことは","キューがロックフリーだと",
                   "作りたいものを、","何より大切なのは、","リードが出すカードは三種類。",
                   "リードはいちごを薦めて","キャッシュヒット率、",
                   "そこで、この三つの習慣を仕組みにしました。",
                   "金曜までに木を100本切るなら？ リードは斧ではなく",
                   "ライブのルーティンググラフが、それぞれの等級を"):
        if s.startswith(prefix) and len(s)>len(prefix):
            return prefix+"\n"+s[len(prefix):]
    opts=[]
    for k in range(1,len(s)):
        a,b=s[:k],s[k:]
        if b[0] in "。、？！％」ゃゅょぁぃぅぇぉっッャュョー・" or a[-1] in "「 " or b[0]==" ":
            continue
        if re.search(r"[A-Za-z0-9.％%]$",a) and re.match(r"[A-Za-z0-9.％%]",b):
            continue
        if re.search("[ァ-ヺー]$",a) and re.match("[ァ-ヺー]",b):
            continue
        left,right=width(a),width(b)
        weight=abs(left-right)+max(0,max(left,right)-limit)*6
        if a[-1] in "。、？」":
            weight-=26
        elif a[-1] in "のはがにとへをもで":
            weight-=12
        if b[0] in "のはがにとへをも":
            weight+=16
        opts.append((weight,a+"\n"+b))
    assert opts,s
    return min(opts)[1]

def intervals(row,chars,markers):
    text=row["spokenJa"]
    i=0
    times=[row["speechStartMs"]]
    for mark in markers:
        needle=mark if isinstance(mark,str) else mark[1]
        i=text.index(needle,i+1)
        times.append(chars[row["sourceCharStart"]+i]["startMs"])
    times.append(row["speechEndMs"])
    assert all(a<b for a,b in zip(times,times[1:])),(row["step"],times)
    return times

def companion():
    compact=load(D/"en-v3-ja-captions.json")["steps"]
    rows=load(EN/"sync-manifest.json")["steps"]
    assert len(rows)==len(compact)==76
    cues=[]
    for r,c in zip(rows,compact):
        assert c["index"]==r["step"]
        x=wrap(c["ja"],52)
        assert x.replace("\n","")==c["ja"]
        cues.append((r["speechStartMs"],r["speechEndMs"],x))
    return cues

def tracks(rows,by_step):
    out=dict(ja=[],en=[],ko=[])
    en,ko=source("en"),source("ko")
    for lang,lines in (("en",en),("ko",ko)):
        assert " ".join(x.replace("\n"," ") for x in lines)==" ".join(r[lang] for r in rows)
    assert len(ko)==len(rows)
    for j,r in enumerate(rows):
        marks=J_BREAKS.get(j,[])
        ts=intervals(r,by_step[j],marks)
        text=r["ja"]
        starts=[0]
        for mark in marks:
            starts.append(text.index(mark if isinstance(mark,str) else mark[0],starts[-1]+1))
        starts.append(len(text))
        ja=[wrap(text[a:b].strip()) for a,b in zip(starts,starts[1:])]
        assert re.sub(r"\s","","".join(ja))==re.sub(r"\s","",text)
        out["ja"].extend(zip(ts,ts[1:],ja))
        assert ko[j].replace("\n"," ")==r["ko"]
        out["ko"].append((ts[0],ts[-1],ko[j]))
    j=0
    while j<len(rows):
        last=MERGED.get(j,j)
        start=len(out["en"])
        boundaries=intervals(rows[j],by_step[j],E_BREAKS.get(j,[]))
        boundaries[-1]=rows[last]["speechEndMs"]
        parts=en[start:start+len(boundaries)-1]
        assert " ".join(x.replace("\n"," ") for x in parts)==" ".join(x["en"] for x in rows[j:last+1]),j
        out["en"].extend(zip(boundaries,boundaries[1:],parts))
        j=last+1
    assert [c[2] for c in out["en"]]==en
    return out

def clock(t,sep):
    s,ms=divmod(t,1000)
    m,s=divmod(s,60)
    h,m=divmod(m,60)
    return f"{h:02d}:{m:02d}:{s:02d}{sep}{ms:03d}"

def render(cues,vtt):
    parts=["WEBVTT\n\n"] if vtt else []
    end=0
    sep="." if vtt else ","
    for i,(a,b,txt) in enumerate(cues,1):
        assert end<=a<b and 1<=len(txt.splitlines())<=2 and "-->" not in txt
        assert all(line.strip() for line in txt.splitlines())
        end=b
        number="" if vtt else f"{i}\n"
        parts.append(f"{number}{clock(a,sep)} --> {clock(b,sep)}\n{txt}\n\n")
    return "".join(parts)

def build():
    go_lock()
    z=load(SYNC)
    by_step={}
    for c in z["chapters"]:
        chars=load(MASTER/c["characterFile"])["characters"]
        for j in range(c["firstStep"],c["lastStep"]+1):
            by_step[j]=chars
    z["subtitleTracks"]=[]
    for language,cues in tracks(z["steps"],by_step).items():
        p=MASTER/f"werkschaft-tour-ja-{language}"
        p.with_suffix(".srt").write_text(render(cues,False))
        p.with_suffix(".vtt").write_text(render(cues,True))
        print(language,len(cues),min(b-a for a,b,_ in cues),max(b-a for a,b,_ in cues))
        z["subtitleTracks"].append(dict(language={"ja":"jpn","en":"eng","ko":"kor"}[language],
                                         default=language=="ja",cues=len(cues)))
    assert COMPANION.read_text()==render(companion(),True)
    print(COMPANION.name,sha(COMPANION))
    save(SYNC,z)

if __name__=="__main__":
    build()
