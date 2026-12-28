"""Independent picture proof for first reveals, including two low-opacity Hangul spans."""
import sys,statistics,math
from pathlib import Path
sys.path.insert(0,str(Path(__file__).resolve().parent))
from video import *

def measure():
    # Read luminance from the final encoded video triplets. The caret advances as soon as
    # the first glyph starts fading, which is detectable even when its initial alpha is 0.018.
    states=load(QA/"dictation.json")
    pictures=load(QA/"pictures.json")
    assert pictures["movie"]==digest(FINAL)
    row=z['steps'][72]
    records=[]
    for i,m in enumerate((x for x in load(OUTPUT/"chapters/ch08.json")["cues"] if x['step']==72),1):
        f=m["firstVisibleFrame"]
        tri=pictures['wordTriplets'][(i-1)*3:i*3]
        assert tri==[f-1,f,f+3]
        p=PICS/f"word-{i:02}.png"
        assert digest(p)==pictures['files'][p.name]
        buf=ffv("-i",p,"-pix_fmt","gray","-f","rawvideo","-threads","1","-")
        w,h=1480,270
        assert len(buf)==w*h*3
        reveal=states[f-row["startFrame"]]
        assert reveal["count"]==i and reveal["words"][-1]==m["spokenKo"]
        x,y,cw,ch=reveal['caret'][0]
        cx=round((x+cw/2)*1.5-220)
        y0,y1=round(y*1.5-450+5),round((y+ch)*1.5-450-5)
        assert 4<cx<w-4 and 0<=y0<y1<=h
        def brightness(panel):
            return round(statistics.median(max(buf[(panel*h+k)*w+cx-2:(panel*h+k)*w+cx+3]) for k in range(y0,y1)),2)
        before,at,later=[brightness(k) for k in range(3)]
        delay=f*1600-m["startSample"]
        assert 0<delay<=1600
        print(i,m['spokenKo'],f,round(delay/48,3),before,at,later)
        assert at-before>60 and later-before>60
        records.append(dict(frame=f,delaySamples=delay,word=m['spokenKo'],luma=[before,at,later]))
    assert len(records)==11
    save(QA/"caret.json",records)

if __name__=="__main__":
    measure()
