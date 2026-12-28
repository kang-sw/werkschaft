from base import *
import array
for i,t in enumerate(load('takes.json'),1):
 fn=stem(i,t)
 w=load(R/(fn+'.json'))['words']
 v=load(R/(fn+'.plan.json'))
 assert norm(''.join(r['text'] for r in w))==norm(v['input'])
 pcm=ff('-i',R/(fn+'.mp3'),'-map','0:a:0','-af','aresample=48000,aformat=channel_layouts=stereo','-ar','48000','-ac','2','-f','f32le','-')
 assert len(pcm)%8==0
 Path(f'dry{i}.raw').write_bytes(pcm)
 f=array.array('f',pcm)
 def db(peak):return round(20*math.log10(max(peak,1e-10)),1)
 def peak(a,b):return db(max(map(abs,f[round(a*96000):round(b*96000)])))
 secs=len(pcm)/384000
 print(fn,len(v['tokens']),secs,w[-1]['end'],w[-1]['end']-secs,'dBFS start & end 2ms',peak(0,.002),peak(secs-.002,secs),'last 10ms',peak(secs-.01,secs))
 if i==8:
  for j in range(16800,21800,100):
   print(j,' '.join(f'{peak(k/1000,(k+10)/1000):5}' for k in range(j,j+100,10)))
