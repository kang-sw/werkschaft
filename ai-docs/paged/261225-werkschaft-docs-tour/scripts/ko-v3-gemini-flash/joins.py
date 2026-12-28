"""Extract chapter joins, inserted edits and Step 72 at native speed for audio() listening."""
import sys
from pathlib import Path
sys.path.insert(0, str(Path(__file__).resolve().parent))
from base import *
import align, qa


def main():
    align.clearance()
    z = load(MASTER/SYNC)
    intervals = []
    end = z["totalFrames"]*SPF
    for c in z["chapters"]:
        t = c["startFrame"]*SPF
        intervals.append((c["id"]+"-join",max(0,t-2*HZ),t+2*HZ))
        shift = c["voiceOffsetSamples"]
        for p in c["pauseEdits"]:
            pos = shift+p["sourceSample"]
            intervals.append(("after-"+str(p["afterStep"]),max(0,pos-2*HZ),min(end,pos+p["addedSamples"]+2*HZ)))
            shift += p["addedSamples"]
    s = z["steps"][72]
    intervals.extend([("dictation",s["startFrame"]*SPF,s["endFrame"]*SPF), ("end",end-3*HZ,end)])
    for f in (WAV,AAC):
        for label,a,b in intervals:
            samples = ff("-ss",f"{a/HZ:.9f}","-i",MASTER/f,"-t",f"{(b-a)/HZ:.9f}","-map","0:a:0",
                         "-af","pan=mono|c0=c0","-ar","24000","-f","s16le","-")
            require(abs(len(samples)-(b-a))<1024, "Short listening excerpt")
            dest = ROOT/"listen"/"master"/(label+"-"+Path(f).suffix[1:]+".b64")
            qa.excerpt(dest,samples,0,len(samples)//2)
            print(dest.relative_to(ROOT),round(a/HZ,3),round(b/HZ,3))


if __name__=="__main__":
    main()
