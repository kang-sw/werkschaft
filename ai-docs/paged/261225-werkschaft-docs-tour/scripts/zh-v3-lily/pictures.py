"""Extract contact sheets, full-sized layout checks and two identical clean posters."""
from stage2 import *

assert read(Q/'colors.json')['videoSha']==sha(MP4)
steps=z['steps']
# Prefer full settlement. Preserve the outgoing frame of each chapter and the exact poster.
keys=[r['startFrame']+min(r['frameCount']-1,max(math.ceil(r['visualSettleMs']*FPS/(1000*r['motionRate'])),round(.8*(r['frameCount']-1)))) for r in steps]
for c in z['chapters']:
    keys[c['lastStep']]=c['endFrame']-1
keys[75]=POSTER_FRAME
spots=set(keys[i] for i in [39,*range(40,48),*range(56,66),*range(67,76)])
spots.update((4130,4131,8675,8676,8677,steps[44]['startFrame']+52,steps[73]['startFrame']+60))
d=steps[72]
spots.update((d['startFrame'],d['endFrame']-1))
for g in d['wordAppearanceFrames']:
    spots.update((g-1,g,g+1,g+2))
for event in ['refineMs','sendMs','replyMs','visualSettleMs']:
    g=d['startFrame']+math.ceil(d[event]*FPS/1000)
    spots.update((g-1,g,g+5))
spots=sorted(spots)
assert len(set(keys))==76 and all(0<=g<9648 for g in spots)
def extract(frames,filters,dst):
    sel="select='"+'+'.join(f'eq(n,{f})' for f in frames)+"'"
    ff('-threads','2','-i',MP4,'-an','-sn','-filter_threads','2','-vf',sel+filters,
       '-fps_mode','vfr','-threads','2',dst)
extract(keys,',scale=448:252:flags=lanczos:in_color_matrix=bt709,format=rgb24,tile=4x4',Q/'sheet-%02d.png')
assert all((Q/f'sheet-{i:02}.png').is_file() for i in range(1,6))
extract(spots,',scale=in_color_matrix=bt709:in_range=tv:out_range=pc,format=rgb24',Q/'mux-%03d.png')
images={g:f'mux-{i:03}.png' for i,g in enumerate(spots,1)}
assert all((Q/name).is_file() for name in images.values())
ff('-i',Q/images[POSTER_FRAME],'-an','-frames:v','1','-filter_threads','2','-threads','2',
   '-vf','scale=out_color_matrix=bt601:out_range=pc,format=yuvj444p','-q:v','2','-update','1',S/POSTERS[0])
shutil.copyfile(S/POSTERS[0],S/POSTERS[1])
save(Q/'picture-frames.json',dict(videoSha=sha(MP4),steps=keys,special=images,poster=POSTER_FRAME))
print('76 steps, 5 contact sheets,',len(spots),'full-size frames, poster',POSTER_FRAME)
