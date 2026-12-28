"""Build the release MP4 in scratch. publish.py installs it after QA."""
from stage2 import *

locked()
inputs=ROOT/"chapters.txt"
assert inputs.read_text()=="".join(f"file chapter-{k}.mp4\n" for k in range(8))
for k,c in enumerate(chapters):
    proof=load(CHECKS/f"capture-{k}.json")
    assert proof["signature"]==sha(SYNC) and not proof["errors"]
    assert proof["frames"]==c["frameCount"] and (ROOT/f"chapter-{k}.mp4").is_file()
DRAFT.mkdir(exist_ok=True)
tmp=ROOT/"mux-temp.mp4"
args=["-f","concat","-auto_convert","0","-safe","1","-i",inputs,"-i",MASTER/AAC]
maps=["-map","0:v:0","-map","1:a:0"]
for index,(short,lang,title) in enumerate(TRACKS):
    args.extend(["-i",MASTER/f"werkschaft-tour-ja-{short}.srt"])
    maps.extend(["-map",f"{index+2}:s:0"])
# Snap concat's microsecond timestamps to the 30,000-tick video clock.
clock="setts=pts=round(PTS/1000)*1000:dts=round(DTS/1000)*1000:duration=1000"
ff(*args,*maps,"-map_metadata","-1","-map_chapters","-1","-c:v","copy","-bsf:v",clock,
   "-c:a","copy","-c:s","mov_text",*metadata(),*BT709,*TIMESCALE,tmp)
streams=probe(tmp)
assert [s["codec_name"] for s in streams]==["h264","aac"]+["mov_text"]*3
assert [s["tags"]["language"] for s in streams[2:]]==[t[1] for t in TRACKS]
assert [s["disposition"]["default"] for s in streams[2:]]==[1,0,0]
assert encoded_hash(tmp,"a")==encoded_hash(MASTER/AAC,"a")
assert int(streams[0]["nb_frames"])==z["totalFrames"]
tmp.replace(OUT)
print("Muxed",OUT.name,[(s["codec_name"],s["tags"].get("language"),s["duration"]) for s in streams])
