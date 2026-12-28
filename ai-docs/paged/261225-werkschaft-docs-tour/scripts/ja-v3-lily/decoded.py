"""Prepare close-ups from the decoded movie and audio joins for direct review."""
from stage2 import *
import base64
pictures=load(CHECKS/"picture-frames.json")
assert pictures["hash"]==sha(OUT)
idx={f:i for i,f in enumerate(pictures["special"],1)}
def review_grid(ns,name,effect,layout):
    listing=CHECKS/(name+".txt")
    listing.write_text("".join(f"file mux-{idx[n]:02d}.png\n" for n in ns))
    ff("-f","concat","-safe","1","-i",listing,"-filter_threads","2","-vf",effect+",tile="+layout,
       "-frames:v","1","-threads","2","-update","1",CHECKS/(name+".png"))
trips=r72["firstVisibleFrame"]
for i in (0,4):
    frames=[f+d for f in trips[i:i+4] for d in (-1,0,1)]
    review_grid(frames,"triplets-"+str(i//4+1),"crop=1280:112:320:464,scale=656:58:flags=lanczos","3x"+str(len(frames)//3))
review_grid([f+4 for f in trips],"reveals","crop=1280:120:320:462","1x7")
moments=[f for f in pictures["special"] if all(abs(f-p)>4 for p in trips)]
for i in range(0,len(moments),9):
    review_grid(moments[i:i+9],"spot-"+str(i//9+1),"scale=600:338:flags=lanczos","3x3")
print("Reviewed frame indices",moments,trips)
audio_joins=[(0,4)]+[(c["startFrame"]/FPS-2,4) for c in chapters[1:]]+[(347,12),(365,9.6)]
segments=[]
for start,length in audio_joins:
    buf=ff("-ss",str(start),"-i",OUT,"-t",str(length),"-map","0:a:0","-ac","1","-ar","24000","-f","s16le","-")
    segments.append(buf)
for i,block in enumerate((segments[:4],segments[4:8],segments[8:]),1):
    pcm=bytes(12000).join(block)
    data=ff("-f","s16le","-ac","1","-ar","24000","-i","pipe:0","-c:a","pcm_s16le","-f","wav","-",feed=pcm)
    (CHECKS/f"joins-{i}.b64").write_bytes(base64.b64encode(data))
save(CHECKS/"auditions.json",dict(hash=pictures["hash"],clips=audio_joins))
