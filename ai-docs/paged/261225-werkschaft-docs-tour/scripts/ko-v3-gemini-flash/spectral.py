"""Check speech spectra and join edges using the Darwin Accelerate DFT."""
import sys
from pathlib import Path
sys.path.insert(0,str(Path(__file__).resolve().parent))
from video import *
import math, statistics as st, ctypes as ct
a=ct.CDLL('/System/Library/Frameworks/Accelerate.framework/Accelerate')
N=2048
arr=ct.c_double*N
ini=a.vDSP_DFT_zop_CreateSetupD
ini.restype=ct.c_void_p
q=ct.c_void_p(ini(None,N,1))
assert q
h=arr(*(.5-.5*math.cos(2*math.pi*i/N) for i in range(N)))
z0,rr,ii,im,win=[arr() for x in range(5)]
class pair(ct.Structure):
 _fields_=[('r',ct.POINTER(ct.c_double)),('i',ct.POINTER(ct.c_double))]
s=pair(rr,ii)
bins=650
def dot(a1,a2):
 d=ct.c_double()
 a.vDSP_dotprD(a1,1,a2,1,ct.byref(d),bins)
 return d.value
def specs(x,step):
 u=(ct.c_float*(len(x)//4)).from_buffer_copy(x)
 mono=(ct.c_double*(len(x)//8))()
 a.vDSP_vspdp(u,2,mono,1,len(mono))
 res=[]
 for t in range(0,len(mono)-N,step):
  a.vDSP_vmulD(ct.byref(mono,t*8),1,h,1,win,1,N)
  a.vDSP_DFT_ExecuteD(q,win,z0,rr,im)
  w=(ct.c_double*bins)()
  ct.memmove(ii,im,8*N)
  a.vDSP_zvabsD(ct.byref(s),1,w,1,bins)
  w[0]=w[1]=w[2]=w[3]=0
  e=math.sqrt(dot(w,w))
  if e>1.e-9:a.vDSP_vsdivD(w,1,ct.byref(ct.c_double(e)),w,1,bins)
  res.append((w,e))
 return res
def dist(x,y):return math.sqrt(max(0,2-2*dot(x,y)))*100
def pcm(f):return ff('-i',f,'-map','0:a','-ar','48000','-ac','2','-f','f32le','-')
aac=pcm(FINAL)
assert len(aac)>=z["totalFrames"]*SPF*8
takes=load(ROOT/"api-done.json")["selected"]
import array
rows=[]
for i,c in enumerate(z['chapters'],1):
 t=takes[c['id']]
 dry=pinned(TAKES/f"call-{t['call']:02}"/"dry.f32le",t["decodedSha256"])
 wet=dry
 cut=[]
 for e in c['pauseEdits']:
  pivot=e['sourceSample']*8
  wet=wet[:pivot]+bytes(e['addedSamples']*8)+wet[pivot:]
  cut.extend([e['sourceSample'],e['sourceSample']+e['addedSamples']])
 assert sha(wet)==c['readSha256']
 restored=wet
 for pause in c.get('pauseEdits',[]):
  p=round(pause['sourceSeconds']*48000)*8
  n=pause['addedSamples']*8
  assert not any(restored[p:p+n])
  restored=restored[:p]+restored[p+n:]
 assert restored==dry
 offset=c['leadSamples']*8
 wave=pcm(OUTPUT/c['audioFile'])[offset:offset+len(wet)]
 idx=c['voiceOffsetSamples']*8
 audio=aac[idx:idx+len(wet)]
 assert len(audio)==len(wave)==len(wet)
 f=specs(dry,960)
 g=specs(wet,960)
 j=specs(wave,960)
 k=specs(audio,960)
 out=[]
 for n,(w,e) in enumerate(g):
  if e<10:continue
  m=n
  for pause in c.get('pauseEdits',[]):
   if m*.02+N/96000>pause['sourceSeconds']:m-=pause['addedSamples']//960
  assert m<len(f)
  d=f[m][0]
  out.append([dist(d,w),dist(d,j[n][0]),dist(j[n][0],k[n][0]),dist(d,k[n][0])])
 def stats(data):return [round(st.median(a),4) for a in zip(*data)]
 thirds=[stats(out[m*len(out)//3:(m+1)*len(out)//3]) for m in range(3)]
 print('ch',i,len(out),'dry-edit,dry-WAV,WAV-AAC,dry-AAC',stats(out),'thirds',thirds,'max edit distance',max(row[0] for row in out))
 assert max(row[0] for row in out)<.001
 peaks=[]
 for pos in [c['startFrame']*1600,c['endFrame']*1600]+[idx//8+n for n in cut]:
  x=array.array('f',aac[max(0,pos-48)*8:(pos+48)*8])
  peak=round(20*math.log10(max(1e-9,max(map(abs,x)))),1)
  print('join s',round(pos/48000,3),'peak ±1ms',peak)
  assert peak<-60
  peaks.append(peak)
 rows.append(dict(chapter=c['chapter'],windows=len(out),median=stats(out),thirds=thirds,peak=peaks))
save(QA/'spectral.json',rows)
