"""Shared production paths, locked inputs and media helpers for JA v3 Stage 2."""
from base import *
import master

if sys.argv[1:2]!=["GO_STAGE2_CH0708"]:
    raise SystemExit("Requires GO_STAGE2_CH0708")
ROOT=HERE/"stage2"
MARK=HERE/"fix0708"/"accepted.json"
from rebuild0708 import stem as take
CHECKS=ROOT/"qa"
DRAFT=ROOT/"draft"
OUT=DRAFT/"werkschaft-tour-ja-v3-lily.mp4"
POSTERS=["werkschaft-tour-ja-v3-poster.jpg","poster-ja-v3.jpg"]
TRACKS=[("ja","jpn","日本語"),("en","eng","English"),("ko","kor","한국어")]
source=load(HERE/"stage1-report.json")
z=load(SYNC)
rows=z["steps"]
chapters=z["chapters"]
r72=rows[72]
assert sha(SYNC)==source["files"][SYNC.name]=="0c9067b1ab53f35ae056ad0094fb07eed72249fa530cd8f779928f148e408926"
assert (len(rows),len(chapters),z["fps"],z["totalFrames"],z["durationSeconds"])==(76,8,30,11238,374.6)
assert (r72["startFrame"],r72["endFrame"],r72["motionRate"])==(10469,10662,1)
assert z["audio"]["tempo"]==1 and all(c["tempo"]==1 for c in chapters)
assert sha(D/"document.html")=="6702612d7f76f195a7c3a1764be1987984f99f44ff272218067e6a687b915875"==z["documentSha256"]==source["deck"]["document.html"]
assert all(p.resolve()==p for p in (D,V,ROOT,CHECKS,DRAFT))
def locked():
    before=load(HERE/"inputs.json")
    for f,h in source["deck"].items():
        assert sha(D/f)==h and sha(B/f)==before["deck-ja-v3/"+f]
    for f,h in source["files"].items():
        assert sha(MASTER/f)==sha(V/f)==h,f
    assert sha(COMPANION)==source["companionSha256"]
    assert load(D/"narration-manifest.json")["voiceoverScript"]["sha256"]==sha(D/"voiceover-script.md")

def inspect(*args):
    return json.loads(sp.check_output(["ffprobe","-v","error",*args,"-of","json"]))

def encoded_hash(path,mode):
    filt=["-bsf:v","filter_units=remove_types=7|8"] if mode=="v" else []
    return ff("-i",path,"-map","0:"+mode,"-c","copy",*filt,"-f","hash","-hash","sha256","-").decode().strip()

def contents(path):
    return sorted(str(p.relative_to(path)) for p in path.rglob("*") if p.is_file())

def metadata():
    args=["-metadata:s:a:0","language=jpn","-metadata:s:a:0","handler_name=日本語"]
    for i,(_,code,title) in enumerate(TRACKS):
        args.extend([f"-metadata:s:s:{i}","language="+code,f"-metadata:s:s:{i}","handler_name="+title,
                     f"-metadata:s:s:{i}","title="+title,f"-disposition:s:{i}","default" if i==0 else "0"])
    return args

BT709=["-colorspace","bt709","-color_primaries","bt709","-color_trc","bt709","-color_range","tv"]
TIMESCALE=["-video_track_timescale","30000","-movie_timescale","48000","-movflags","+faststart"]
TAG="h264_metadata=colour_primaries=1:transfer_characteristics=1:matrix_coefficients=1:video_full_range_flag=0"
def keyframes():
    assert rows[-1]["endFrame"]-6==11232
    return [r["endFrame"]-6 if r["step"] in (8,15,21,33,39,44,47,48,51,59,65,73,75)
            else r["startFrame"]+round((r["frameCount"]-1)*.8) for r in rows]

def spotframes():
    keys=keyframes()
    frames={keys[j] for j in (39,40,44,48,51,58,65,73,75)}
    frames.update(rows[j]["startFrame"] for j in (40,48))
    frames.add(rows[39]["endFrame"]-1)
    frames.update([r72["startFrame"],*r72["firstVisibleFrame"],r72["endFrame"]-1])
    frames.update(f+d for f in r72["firstVisibleFrame"] for d in (-1,1,4))
    for k in ("refineMs","sendMs","replyMs","visualSettleMs"):
        frames.add(r72["startFrame"]+math.ceil(r72[k]*FPS/1000)+4)
    return sorted(frames)
