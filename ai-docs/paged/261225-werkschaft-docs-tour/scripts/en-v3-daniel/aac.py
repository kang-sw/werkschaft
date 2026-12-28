from master import *
assert z['audio']['masterWavEbuLufsTruePeakLra'][0]==-16
out=S/(name+'.mp4')
if not Path('qa/first.mp4').exists():
 out.rename('qa/first.mp4')
ff('-i',S/audio,'-c:a','aac','-aac_coder','fast','-profile:a','aac_low','-b:a','192k','-f','adts','joined.aac')
ff('-itsoffset','-0.021333333333','-i','joined.aac','-map','0:a','-c','copy','-bsf:a','aac_adtstoasc','final.m4a')
r=ebu('final.m4a')
print('AAC',r)
assert r[0]==-16 and r[1]<=-2.3
z['audio'].update(aacEbuLufsTruePeakLra=r,encoder='FFmpeg native AAC, fast coder, 192 kb/s target')
save(S/'sync-manifest.json',z)
