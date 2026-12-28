from wavecheck import *
from master import ff
import struct

z=read(MASTER/SYNC)
r=z['steps'][72]
s0=z['chapters'][7]['voiceOffsetSamples']
a=s0+17000*48
b=s0+21300*48
t,source_pcm,_=source(8)
source_pcm=source_pcm[17000*384:21300*384]
original=array.array('f',source_pcm)[::2]
times=[(o-17000)*48 for o in r['measuredSourceOnsetsMs']]
def dot(x,y):
    return sum(a*b for a,b in zip(x,y))
def lag(sample,i):
    # 40 ms attack, coarse sample grid, then sub-millisecond refinement.
    x=original[i:i+1920:6]
    def similarity(offset):
        y=sample[i+offset:i+offset+1920:6]
        return dot(x,y)/(math.sqrt(dot(x,x)*dot(y,y)) or 1)
    rough=max(range(-1600,1601,4),key=similarity)
    best=max(range(rough-4,rough+5),key=similarity)
    return best,round(similarity(best),4)
for format in (WAV,AAC):
    pcm=ff('-i',MASTER/format,'-map','0:a:0','-af',f'atrim=start_sample={a}:end_sample={b}','-f','f32le','-')
    assert len(pcm)==(b-a)*8
    decoded=array.array('f',pcm)[::2]
    offsets=[lag(decoded,i) for i in times]
    print(format,offsets)
    assert max(abs(x[0]) for x in offsets)<48 and min(x[1] for x in offsets)>.87
    for (off,c),tm,frame in zip(offsets,times,r['wordAppearanceFrames'],strict=True):
        assert 0<frame*SPF-(a+tm+off)<=SPF
    if format==AAC:
        parts=[pcm[i*8:j*8] for i,j in zip(times,times[1:]+[len(decoded)])]
        listen('aac',bytes(384*300).join(parts),name='master-phrases')
print('picture delay ms',[round(f/30*1000-(a+t)/48,3) for f,t in zip(r['wordAppearanceFrames'],times)])
