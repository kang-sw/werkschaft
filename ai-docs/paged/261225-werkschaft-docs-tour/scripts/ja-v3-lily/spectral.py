"""Compare each uninterrupted part of the take at its exact sample offset."""
from stage2 import *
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
def stats(data):
    return [round(st.median(col),4) for col in zip(*data)]
aac=pcm(OUT)
selected=load(MARK)["selected"]
report=[]
for i,c in enumerate(chapters,1):
    src=take(i,c["selectedPass"]).with_suffix(".f32")
    assert sha(src)==selected[i-1]["pcmSha256"]
    dry=src.read_bytes()
    wave=pcm(MASTER/c["audioFile"])
    assert len(dry)==8*c["sourceSamples"] and len(wave)==8*c["audioSamples"]
    pause=c["pauseEdits"]
    assert not pause if i!=8 else len(pause)==1
    samples=c["sourceSamples"]
    start=c["voiceOffsetSamples"]
    cuts=[0,*[p["sourceSample"] for p in pause],samples]
    shift=0
    data=[]
    peaks=[]
    edges=[c["startFrame"]*SPF,c["endFrame"]*SPF]
    for n,(lo,hi) in enumerate(zip(cuts,cuts[1:])):
        count=(hi-lo)*8
        first=(start+lo+shift)*8
        left=(c["leadSamples"]+lo+shift)*8
        # 73,600 samples are not an integer number of 20 ms hops. Restart both clocks at the splice.
        d=dry[lo*8:hi*8]
        w=wave[left:left+count]
        enc=aac[first:first+count]
        assert len(d)==len(w)==len(enc)==count
        for (u,energy),(v,_),(b,_) in zip(specs(d,960),specs(w,960),specs(enc,960)):
            if energy>=10:
                data.append([dist(u,v),dist(v,b),dist(u,b)])
        if n<len(pause):
            gap=pause[n]["addedSamples"]
            assert gap==73600 and hi==1282589
            seam=start+hi+shift
            edges.extend([seam,seam+gap])
            assert not any(array.array("f",aac[(seam+4800)*8:(seam+gap-4800)*8]))
            shift+=gap
    assert c["leadSamples"]+samples+shift+c["tailSamples"]==c["audioSamples"]
    assert data and max(stats(data))<2,(i,stats(data))
    thirds=[stats(data[m*len(data)//3:(m+1)*len(data)//3]) for m in range(3)]
    for pos in edges:
        peak=db(max(map(abs,array.array("f",aac[max(0,pos-48)*8:(pos+48)*8]))))
        assert peak<-70,(pos,peak)
        peaks.append(peak)
    report.append(dict(chapter=c["chapter"],windows=len(data),median=stats(data),thirds=thirds,peaks=peaks))
    print(c["id"],len(data),"dry/WAV, WAV/AAC, dry/AAC",stats(data),"join and splice peaks",peaks,flush=True)
save(CHECKS/"spectral.json",dict(hash=sha(OUT),chapters=report))
