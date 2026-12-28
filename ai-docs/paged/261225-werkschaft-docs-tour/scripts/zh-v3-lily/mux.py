"""Assemble the reviewed chapters in scratch. publish_stage2.py delivers the verified movie."""
from stage2 import *

pins()
capture_proofs()
check_captions(z,V,D/'en-v3-subtitles')
assert not MP4.exists(), 'Existing staged movie'
tmp=W/'assembly.mp4'
subs=[]
for t in z['subtitleTracks']:
    subs.extend(['-i',V/t['srt']])
# The native M4A already carries its -1024 AAC priming packet and exact duration.
# Snap concat's microsecond rounding back to 30 fps on the 30,000 Hz movie video track.
ff(*CONCAT_ARGS,'-i',V/AAC,*subs,
   '-map','0:v:0','-map','1:a:0','-map','2:s:0','-map','3:s:0','-map','4:s:0',
   '-map_metadata','-1','-map_chapters','-1','-c:v','copy','-c:a','copy','-c:s','mov_text',
   '-bsf:v','setts=pts=round(PTS/1000)*1000:dts=round(DTS/1000)*1000:duration=1000',
   *FINAL_ARGS,tmp)
v,a,*subs=probe(tmp)
assert v['codec_name']=='h264' and int(v['nb_frames'])==9648
assert a['codec_name']=='aac' and int(a['duration_ts'])==15436800
assert [t['codec_name'] for t in subs]==['mov_text']*3
assert [t['tags']['language'] for t in subs]==['zho','eng','kor']
assert [t['disposition']['default'] for t in subs]==[1,0,0]
tmp.rename(MP4)
print(NAME,'staged',MP4.stat().st_size,'bytes',sha(MP4))
