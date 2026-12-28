"""Stream-copy the reviewed audio and chapters, preserving AAC priming and the 30 Hz picture grid."""
import sys
from pathlib import Path
sys.path.insert(0,str(Path(__file__).resolve().parent))
from video import *

def payload(path,stream,skip_parameters=False):
    skip=("-bsf:v","filter_units=remove_types=7|8") if skip_parameters else ()
    return ffv("-i",path,"-map","0:"+stream,"-c","copy",*skip,"-f","hash","-hash","sha256","-").decode().strip()

def mux():
    deck=verify_intake()
    assert digest(QA/"preflight.json")== (QA/"approved-preflight").read_text().strip()
    assert load(QA/"preflight.json")["sha"]==deck["document.html"]
    parts=[VROOT/f"chapter-{i}.mp4" for i in range(8)]
    assert (VROOT/"chapters.txt").read_text()=="".join("file "+p.name+"\n" for p in parts)
    for i,(p,c) in enumerate(zip(parts,z["chapters"],strict=True)):
        assert not p.is_symlink()
        proof=load(QA/f"capture-{i}.json")
        assert proof==dict(sha=deck["document.html"],errors=[],frames=c["frameCount"])
        v,=probev(p,"-show_streams")["streams"]
        assert int(v["nb_frames"])==c["frameCount"] and v["time_base"]=="1/30000"
        assert v["width"]==1920 and v["height"]==1080 and v["avg_frame_rate"]=="30/1"
    inter=VROOT/"joined.mp4"
    # The concat demuxer uses microsecond time. Restore exact ticks after each chapter boundary.
    common=("-map_metadata","-1","-movie_timescale","48000","-video_track_timescale","30000",
            "-metadata:s:a:0","language=kor","-metadata:s:s:0","language=kor","-metadata:s:s:1","language=eng",
            "-disposition:s:0","default","-disposition:s:1","0","-movflags","+faststart")
    ffv("-f","concat","-safe","1","-auto_convert","0","-i",VROOT/"chapters.txt","-i",OUTPUT/AAC,
        "-i",OUTPUT/(SUBS+"ko.srt"),"-i",OUTPUT/(SUBS+"en.srt"),"-map","0:v","-map","1:a","-map","2:s","-map","3:s",
        "-c:v","copy","-bsf:v","setts=pts=round(PTS/1000)*1000:dts=round(DTS/1000)*1000:duration=1000",
        "-c:a","copy","-c:s","mov_text",*common,inter)
    ffv("-i",inter,"-map","0","-c","copy",
        "-bsf:v","h264_metadata=colour_primaries=1:transfer_characteristics=1:matrix_coefficients=1:video_full_range_flag=0",
        "-colorspace","bt709","-color_primaries","bt709","-color_trc","bt709","-color_range","tv",*common,FINAL)
    video=payload(FINAL,"v",True)
    audio=payload(FINAL,"a")
    assert video==payload(inter,"v",True)
    assert audio==payload(inter,"a")==payload(OUTPUT/AAC,"a")
    save(QA/"payloads.json",dict(video=video,audio=audio,sha256=digest(FINAL)))
    print("Payloads match through BT.709 tagging",video,audio)
    print(FINAL.name,FINAL.stat().st_size,digest(FINAL))

if __name__=="__main__":
    mux()
