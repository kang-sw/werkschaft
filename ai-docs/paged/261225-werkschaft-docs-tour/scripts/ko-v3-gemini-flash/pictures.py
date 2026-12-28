"""Extract lossless frames from the actual MP4 for visual review. No browser screenshots here."""
import sys
from pathlib import Path
sys.path.insert(0,str(Path(__file__).resolve().parent))
from video import *

def selection(frames):
    return "select='"+"+".join(f"eq(n,{n})" for n in frames)+"'"

def pictures():
    assert load(QA/'payloads.json')['sha256']==digest(FINAL)
    pre=load(QA/'preflight.json')
    samples=[item["frame"] for item in pre["images"] if item['step']!=72]
    row=z["steps"][72]
    marks=[c for c in load(OUTPUT/"chapters/ch08.json")["cues"] if c["step"]==72]
    words=[c["firstVisibleFrame"] for c in marks]
    detail=[m+d for m in words for d in (-1,0,3)]
    assert len(detail)==33 and detail==sorted(set(detail))
    events={k:row["startFrame"]+row[k]*30//1000+1 for k in ("refineMs","sendMs","replyMs","visualSettleMs")}
    # Show the last all-words frame and the action and transition around every event.
    extra=[row["startFrame"],row["endFrame"]-1,words[-1]+6]
    for k,n in events.items():
        extra.extend([n-1,n])
        if k!="visualSettleMs": extra.append(n+5)
    samples=sorted(set(samples+extra))
    keys=[r["startFrame"]+round((r["frameCount"]-1)*.8) for r in z["steps"]]
    for i in [8,15,21,33,39,47,59,65,75]: keys[i]=z["steps"][i]["endFrame"]-6
    assert len(set(keys))==76 and keys[-1]==POSTER_FRAME and samples[-1]==POSTER_FRAME
    # Generate an overview and full-size spot checks in a single decode pass.
    graph=("[0:v:0]split=3[a][b][c];[a]"+selection(keys)+",scale=448:252:flags=lanczos:in_color_matrix=bt709:in_range=tv:out_range=pc,format=rgb24,tile=4x4[s];"
           "[b]"+selection(samples)+",scale=iw:ih:in_color_matrix=bt709:in_range=tv:out_range=pc,format=rgb24[f];"
           "[c]"+selection(detail)+",crop=1480:270:220:450,scale=iw:ih:in_color_matrix=bt709:in_range=tv:out_range=pc,format=rgb24,tile=1x3[w]")
    def output(label,tag):
        return ["-map","["+label+"]","-fps_mode","vfr","-threads","2","-c:v","png",PICS/(tag+"-%02d.png")]
    ffv("-i",FINAL,"-filter_complex",graph,*output("s","sheet"),*output("f","mux"),*output("w","word"))
    # Match the final-title framing of EN v3, six frame intervals before the end.
    poster=VROOT/POSTERS[0]
    ffv("-i",PICS/f"mux-{len(samples):02}.png","-vf","scale=iw:ih:out_range=pc:out_color_matrix=bt601,format=yuvj444p",
        "-frames:v","1","-q:v","1","-threads","2","-update","1",poster)
    shutil.copyfile(poster,VROOT/POSTERS[1])
    assert digest(poster)==digest(VROOT/POSTERS[1])
    files={}
    for tag,number,wh in (("sheet",5,(1792,1008)),("word",11,(1480,810)),("mux",len(samples),(1920,1080))):
        for i in range(1,number+1):
            p=PICS/f"{tag}-{i:02}.png"
            with p.open("rb") as f:
                b=f.read(24)
            assert b[:8]==b"\x89PNG\r\n\x1a\n" and struct.unpack(">II",b[16:24])==wh
            files[p.name]=digest(p)
    assert len(files)==len(list(PICS.glob('*.png')))
    save(QA/"pictures.json",dict(movie=digest(FINAL),poster=digest(poster),posterFrame=POSTER_FRAME,
         samples=samples,sheet=keys,wordTriplets=detail,events=events,files=files))
    print("Poster",POSTER_FRAME,digest(poster))
    print("Sheets",len(keys),"steps")
    print("Onsets with previous and +3 frames",words)
    print("Events",events)
    print("Mux stills",list(enumerate(samples,1)))

if __name__=="__main__":
    pictures()
