"""Verify the stream and container tags, correcting missing BT.709 VUI without a re-encode."""
from stage2 import *
fields=("color_primaries","color_transfer","color_space","color_range")
def colours(p):
    v=probe(p)[0]
    return [v.get(f) for f in fields]
expected=["bt709","bt709","bt709","tv"]
initial=colours(OUT)
if initial!=expected:
    temp=ROOT/"tagged.mp4"
    ff("-i",OUT,"-map","0","-c","copy","-bsf:v",TAG,*BT709,*metadata(),*TIMESCALE,temp)
    for mode in ("a","v"):
        assert encoded_hash(temp,mode)==encoded_hash(OUT,mode)
    assert colours(temp)==expected
    temp.replace(OUT)
assert colours(OUT)==expected
save(CHECKS/"colours.json",dict(before=initial,final=colours(OUT),retagged=initial!=expected,sha=sha(OUT)))
print("BT.709 TV range",initial,"=>",colours(OUT))
