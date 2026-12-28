"""Inspect BT.709, correcting the H.264 header only when needed."""
from stage2 import *

def tagged(path):
    v=probe(path)[0]
    return v.get('color_range')=='tv' and all(v.get(k)=='bt709' for k in ('color_space','color_transfer','color_primaries'))

picture=picture_hash(*CONCAT_ARGS)
assert picture_hash('-i',MP4)==picture
corrected=not tagged(MP4)
if corrected:
    tmp=W/'bt709.mp4'
    ff('-i',MP4,'-map','0','-c','copy','-bsf:v',
       'h264_metadata=colour_primaries=1:transfer_characteristics=1:matrix_coefficients=1:video_full_range_flag=0',
       *FINAL_ARGS,tmp)
    assert tagged(tmp) and picture_hash('-i',tmp)==picture
    assert packets(MP4,'a:0')==packets(tmp,'a:0')
    tmp.replace(MP4)
assert tagged(MP4)
assert packets(V/AAC,'a:0')==packets(MP4,'a:0')
save(Q/'colors.json',dict(videoSha=sha(MP4),picture=picture,headerCorrected=corrected))
print('BT.709 TV range, unchanged picture slices and AAC packets',picture,'header corrected',corrected)
