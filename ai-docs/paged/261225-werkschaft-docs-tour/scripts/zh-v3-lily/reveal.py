"""Measure the caret advance in the decoded movie at each of the nine phrase reveals."""
from stage2 import *
data=read(Q/'picture-frames.json')
assert sha(MP4)==data['videoSha']
pics=data['special']
r=z['steps'][72]
firsts=r['wordAppearanceFrames']
g=next(s for s in read(Q/'preflight.json')['samples'] if s['global']==firsts[-1])
bounds=[e['xywh'] for e in g['geometry']['.wd6']]
width,height=1280,86
frames=[f+u for f in firsts for u in (-1,0,1)]
rgb=ff('-threads','2','-framerate','30','-f','image2pipe','-c:v','png','-i','pipe:0',
       '-filter_threads','2','-vf',f'crop={width}:{height}:310:480,format=rgb24','-pix_fmt','rgb24',
       '-f','rawvideo','-threads','2','-',feed=b''.join((Q/pics[str(f)]).read_bytes() for f in frames))
size=width*height*3
assert len(rgb)==size*len(frames)
def score(n,x0):
    im=memoryview(rgb)[size*n:size*(n+1)]
    best=0
    for x in range(round(x0)-310-5,round(x0)-310+6):
        count=0
        for y in range(8,height-8):
            i=3*(y*width+x)
            red,green,blue=im[i:i+3]
            if blue>185 and blue-red>=66 and blue-green>=38:
                count+=1
        best=max(best,count)
    return best
audit=[]
for i,(word,frame,b) in enumerate(zip(SPANS,firsts,bounds,strict=True)):
    x=(b[0]+b[2]+1+1.25)*1.5
    cols=[score(i*3+j,x) for j in range(3)]
    ms=(frame-r['startFrame'])*1000/FPS-r['voiceSync']['words'][i]['atMs']
    audit.append(dict(text=word,frame=frame,columns=cols,delayMs=round(ms,3)))
print(audit)
save(Q/'caret.json',dict(videoSha=data['videoSha'],results=audit))
assert all(a['columns'][0]<8 and min(a['columns'][1:])>24 and 0<a['delayMs']<=1000/FPS for a in audit)
