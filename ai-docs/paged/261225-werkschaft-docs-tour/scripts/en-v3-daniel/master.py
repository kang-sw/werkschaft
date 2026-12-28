from base import *
import wave
z=json.load(open(S/'sync-manifest.json'))
def execute(*args):
 return sp.check_output(['ffmpeg','-nostats','-nostdin','-hide_banner','-y',*args],stderr=sp.STDOUT).decode()
def ebu(file):
 text=execute('-i',file,'-map','0:a','-af','ebur128=peak=true:framelog=verbose','-f','null','-')
 return [float(re.search(k+r':\s+(-?\d+\.\d+)',text.split('Summary:')[-1]).group(1)) for k in ['I','Peak','LRA']]
if __name__=='__main__':
 target='loudnorm=I=-16:TP=-2.8:LRA=11:print_format=json'
 read=['-ar','48000','-ac','2','-f','f32le']
 initial='acompressor=threshold=0.09:ratio=1.6:attack=2:release=75:detection=rms,'
 def measured(s):return json.loads(s[s.rindex('{'):s.rindex('}')+1])
 def normalize(i,c):
  assert c['tempo']==load(S/c['wordFile'])['timeScale']==1
  raw=Path(f'read{i}.raw')
  tmp=c['id']+'.wav'
  before=read+['-i',raw,'-af']
  compI=[-24.19,-23.22,-24.08,-24.24,-24.43,-24.20,-24.08,-23.57][i-1]
  limit=10**((compI+16-3.10)/20)
  guard=f'aresample=192000,alimiter=level=0:limit={limit:.8f}:attack=3:release=45:latency=1,aresample=48000,'
  c['peakGuard']=guard.strip(',')
  m=measured(execute(*before,initial+guard+target,'-f','null','-'))
  chain=initial+guard+target+':linear=true:measured_I={input_i}:measured_LRA={input_lra}:measured_tp={input_tp}:measured_thresh={input_thresh}:offset={target_offset},aresample=48000'.format(**m)
  passed=measured(execute(*before,chain,'-ar','48000','-ac','2','-c:a','pcm_s24le',tmp))
  assert passed['normalization_type']=='linear',(i,m,passed)
  with wave.open(tmp) as w:assert raw.stat().st_size==w.getnframes()*8
  e=ebu(tmp)
  print(i,passed['normalization_type'],m['input_i'],m['input_tp'],e,flush=True)
  return min(-16-e[0],-2.65-e[1])
 from concurrent.futures import ThreadPoolExecutor
 with ThreadPoolExecutor(max_workers=2) as pool:levels=list(pool.map(lambda x:normalize(*x),enumerate(z['chapters'],1)))
 trim=0
 for attempt in range(6):
  data=[]
  for i,c in enumerate(z['chapters']):
   n=c['audioSamples']
   gain=round(levels[i]+trim,4)
   with wave.open(c['id']+'.wav') as w:
    assert n==c['frameCount']*1600==w.getnframes()+c['leadSamples']+c['tailSamples']
    x=ff('-i',c['id']+'.wav','-af',f'volume={gain}dB','-ar','48000','-ac','2','-f','s24le','-')
    assert len(x)==w.getnframes()*6
   buf=b'\0'*(c['leadSamples']*6)+x+b'\0'*(c['tailSamples']*6)
   data.append(buf)
   ff('-f','s24le','-ar','48000','-ac','2','-i','pipe:0','-c:a','pcm_s24le',S/c['audioFile'],feed=buf)
   c['gainTrimDb']=gain
  ff('-f','s24le','-ar','48000','-ac','2','-i','pipe:0','-c:a','pcm_s24le',S/audio,feed=b''.join(data))
  ff('-i',S/audio,'-c:a','aac','-profile:a','aac_low','-b:a','192k','-f','adts','joined.aac')
  ff('-itsoffset','-0.021333333333','-i','joined.aac','-map','0:a','-c','copy','-bsf:a','aac_adtstoasc','final.m4a')
  r=ebu('final.m4a');q=ebu(S/audio)
  print('trim',trim,'WAV',q,'AAC',r,'duration',z['durationSeconds'],flush=True)
  if r[0]==q[0]==-16 and max(q[1],r[1])<=-2.3:break
  trim+=round(-16-(r[0]+q[0])/2,3)
 else:raise RuntimeError('overall integrated loudness or peak out of range')
 for c in z['chapters']:
  c['ebuLufsTruePeakLra']=ebu(S/c['audioFile'])
  print(c['id'],c['ebuLufsTruePeakLra'])
 z['audio']={'masterWavEbuLufsTruePeakLra':q,'aacEbuLufsTruePeakLra':r,'source':'Eight continuous Daniel reads. Native speed throughout. Digital silence extends the existing pause after the dictated request.','processing':initial+'[chapter peakGuard],'+target.split(':print')[0]+':linear=true','sampleRateHz':48000,'channels':2,'bitDepth':24,'mp4Codec':'AAC-LC'}
 save(S/'sync-manifest.json',z)
