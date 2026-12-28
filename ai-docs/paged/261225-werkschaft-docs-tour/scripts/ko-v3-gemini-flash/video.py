"""Shared KO v3 Stage 2 intake and offline QA primitives. All temporary assets stay here."""
import sys
from pathlib import Path
sys.path.insert(0, str(Path(__file__).resolve().parent))
from base import *
import lock, wave, struct
from master import ebu
VROOT=ROOT/"stage2"
QA=VROOT/"qa"
PRE=VROOT/"pre"
PICS=VROOT/"pics"
MOVIE="werkschaft-tour-ko-v3-gemini-flash.mp4"
POSTERS=["poster-ko-v3.jpg","werkschaft-tour-ko-v3-poster.jpg"]
FINAL=VROOT/MOVIE
POSTER_FRAME=10189
CHECK="production-check.md"
SUMS="SHA256SUMS.txt"
PIN="b459ca19c21eb041ef63bdc51a58be11f3e4cbe17711a40c513217cafca7a06c"
STAGE1=json.loads(pinned(ROOT/"stage1-hashes.json","b4ec15529d55e0b848032c1af501db991792c22afc72ace969eea95c86d8d40f"))
z=json.loads(pinned(MASTER/SYNC,STAGE1["outputs"][SYNC]))
assert z["status"]=="draft" and z["documentSha256"]==PIN and z["totalFrames"]==10195
assert z["fps"]==30 and z["samplesPerFrame"]==1600 and z["steps"][72]["frameCount"]==203
assert z["steps"][-1]["endFrame"]-6==POSTER_FRAME

def ffv(*args):
    argv=["ffmpeg","-nostdin","-nostats","-hide_banner","-v","error","-xerror","-y","-threads","2",
          "-filter_threads","2","-filter_complex_threads","2",*args]
    p=subprocess.run(argv,check=False,capture_output=True,cwd=VROOT,env={"PATH":os.environ["PATH"],"LC_ALL":"C","TMPDIR":str(VROOT)})
    if p.returncode or p.stderr.strip():
        raise RuntimeError(f"ffmpeg {args[-1]} returned {p.returncode} "+p.stderr.decode(errors="replace")[-1250:])
    return p.stdout

def probev(path,*args):
    p=run("ffprobe","-v","error",*args,"-of","json",path)
    assert not p.stderr.strip(),p.stderr
    return json.loads(p.stdout)

def frames_for(step):
    row=z["steps"][step]
    return range(row["startFrame"],row["endFrame"])

def manifest_deck():
    deck=STAGE1["deck"].copy()
    if (QA/"css-fix.json").is_file():
        fix=load(QA/"css-fix.json")
        assert fix["original"]==PIN
        deck["document.html"]=deck["preview/index.html"]=fix["changed"]
    return deck

def verify_intake(before=True,syntax=False):
    expected=manifest_deck()
    lock.verify({name:pinned(DECK/name,h) for name,h in expected.items()},z,node=syntax)
    assert digest(DECK/"voiceover-script.md")==MD and digest(DECK/"tts-readings.json")==READ
    for name,h in STAGE1["backup"].items():
        assert digest(BACKUP/name)==h
    assert not OUTPUT.is_symlink() and not any(p.is_symlink() for p in OUTPUT.rglob("*"))
    if before:
        assert sorted(str(p.relative_to(OUTPUT)) for p in OUTPUT.rglob("*") if p.is_file())==sorted(STAGE1["outputs"])
    for name,h in STAGE1["outputs"].items():
        if before or name!=SYNC:
            assert digest(OUTPUT/name)==h
    return expected

def prepared():
    for folder in (VROOT,QA,PRE,PICS):
        folder.mkdir(exist_ok=True)
        assert folder.resolve()==folder
    deck=verify_intake(syntax=True)
    cfg=dict(deck=str(DECK),outputs=str(OUTPUT),sha=deck["document.html"],sync=STAGE1["outputs"][SYNC],
             poster=POSTER_FRAME,preflight={8:[-6],21:[-6],33:[-6],39:[-1],40:[0,-6],47:[-6],
              48:[-6],58:[-6],62:[76,97,134],64:[-6],65:[-6],69:[-6],71:[-6],
              72:[0,10,31,71,104,137,154,166,175,202],75:[-6]})
    save(VROOT/"config.json",cfg)
    print("Preflight",sum(len(a) for a in cfg["preflight"].values()),"frames, 8 chapters, 76 steps")
    print("Input",deck["document.html"],"Stage 1 and backup checks passed.")
    print("Free GB",round(shutil.disk_usage(VROOT).free/1e9,2))
    assert shutil.disk_usage(VROOT).free>1200000000

if __name__=="__main__":
    prepared()
