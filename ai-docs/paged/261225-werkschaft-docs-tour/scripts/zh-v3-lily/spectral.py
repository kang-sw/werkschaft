"""Compare the unedited read to the post-mux signal at identical source sample positions."""
from stage2 import *
import array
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

assert read(Q/'colors.json')['videoSha']==sha(MP4)
aac=pcm(MP4)
assert len(aac)==z['audio']['samples']*8
rows=[]
for c in z['chapters']:
    dry=(RAW/(c['selectedTake']+'.raw')).read_bytes()
    assert hashlib.sha256(dry).hexdigest()==c['sourcePcmSha256']
    wet=(RAW/(c['id']+'-read.raw')).read_bytes()
    lead=c['leadSamples']*8
    idx=c['voiceOffsetSamples']*8
    wave=pcm(V/c['audioFile'])[lead:lead+len(wet)]
    audio=aac[idx:idx+len(wet)]
    assert len(wet)==len(wave)==len(audio)
    joins=[c['startFrame']*SPF,c['endFrame']*SPF]
    # 73,600 samples do not divide evenly by the 960-sample hop. Split all four signals
    # at the exact edit points and restart the analysis after the silence.
    source=target=0
    segments=[]
    for edit in c['pauseEdits']:
        p,n=edit['sourceSample'],edit['addedSamples']
        stop=target+p-source
        segments.append((source,target,p-source))
        assert not any(wet[stop*8:(stop+n)*8])
        joins.extend([idx//8+stop,idx//8+stop+n])
        source,target=p,stop+n
    segments.append((source,target,len(dry)//8-source))
    assert target+len(dry)//8-source==len(wet)//8
    distances=[]
    for a0,b0,count in segments:
        original=dry[a0*8:(a0+count)*8]
        cut=slice(b0*8,(b0+count)*8)
        assert original==wet[cut]
        f,g,j,k=[specs(buf,960) for buf in (original,wet[cut],wave[cut],audio[cut])]
        for (d,_),(w,e),(v,_),(u,_) in zip(f,g,j,k,strict=True):
            if e>=10:
                distances.append([dist(d,w),dist(d,v),dist(v,u),dist(d,u)])
    def stats(data):
        return [round(st.median(col),4) for col in zip(*data)]
    med=stats(distances)
    thirds=[stats(distances[m*len(distances)//3:(m+1)*len(distances)//3]) for m in range(3)]
    assert len(med)==4 and max(row[0] for row in distances)<.001 and max(med)<2,med
    peaks=[]
    for pos in joins:
        buf=array.array('f',aac[max(0,pos-48)*8:(pos+48)*8])
        peak=db(max(map(abs,buf)))
        assert peak<-70,(c['id'],pos,peak)
        peaks.append(peak)
    rows.append(dict(chapter=c['chapter'],windows=len(distances),median=med,thirds=thirds,peak=peaks))
    print(rows[-1])
save(Q/'spectral.json',dict(videoSha=sha(MP4),rows=rows))
