from master import *
out=S/(name+'.mp4')
qa=Path('qa')
keys=[r['startFrame']+max(1,round((r['frameCount']-1)*.8)) for r in z['steps']]
for j in [8,15,21,33,39,47,59,65,75]:keys[j]=z['steps'][j]['endFrame']-6
def sel(frames):return "select='"+'+'.join(f'eq(n,{f})' for f in frames)+"'"
ff('-threads','3','-i',out,'-an','-vf',sel(keys)+',scale=448:252:flags=lanczos,tile=4x4','-fps_mode','vfr','-threads','2','qa/sheet-%02d.png')
special=[keys[39],keys[58],keys[65],8369,8379,8398,8421,8443,8456,8468,8480,8498,8508,8540,keys[75]]
ff('-threads','3','-i',out,'-an','-vf',sel(special),'-fps_mode','vfr','-threads','2','qa/mux-%02d.png')
assert all((qa/f'mux-{i:02}.png').is_file() for i in range(1,len(special)+1))
save(qa/'picture-frames.json',{'steps':keys,'special':special})
print(special)
