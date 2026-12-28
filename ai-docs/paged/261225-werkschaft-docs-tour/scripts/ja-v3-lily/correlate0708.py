"""Spot-check the final AAC and WAV against the selected native PCM on each typing beat."""
from rebuild0708 import *
MASTER=OUT
SYNC=OUT/SYNC.name
from operator import mul
z=load(SYNC)
c=z["chapters"][-1]
x=z["steps"][72]
src=source_pcm(stem(8,c["selectedPass"]).with_suffix(".f32"))[::2]
def correlation(a,b):
    return sum(map(mul,a,b))/math.sqrt(sum(map(mul,a,a))*sum(map(mul,b,b)))
start=348*HZ
for path in [MASTER/WAV,MASTER/AAC]:
    mono=array.array("f",ff("-ss","348","-i",path,"-t","9","-ac","1","-ar",str(HZ),"-f","f32le","-"))
    for source,w,f in zip(x["sourceSpanOnsetsMs"],x["voiceSync"]["words"],x["firstVisibleFrame"]):
        i=source*48
        absolute=i+c["voiceOffsetSamples"]
        j=absolute-start
        assert absolute==x["startFrame"]*SPF+w["atMs"]*48
        assert 0<=f*SPF-absolute<SPF
        ref=src[i:i+4800:6]
        def score(d):
            return correlation(ref,mono[j+d:j+d+4800:6])
        first=max(range(-1920,1921,48),key=score)
        best=max(range(first-24,first+25),key=score)
        print(path.suffix,w["text"],w["atMs"],f,round((f*SPF-absolute)/48,3),"ms to frame; lag",best,"samples; r",round(score(best),4))
        assert abs(best)<=1 and score(best)>.92
    splice=c["voiceOffsetSamples"]-start+c["pauseEdits"][0]["sourceSample"]
    inner=mono[splice+4800:splice+c["pauseEdits"][0]["addedSamples"]-4800]
    print(path.suffix,"splice interior peak",max(map(abs,inner)))
    assert max(map(abs,inner))<0.00001
print("clamped",sum(c["clampedEndpoints"] for c in z["chapters"]))
print("min settle pad ms",min((r["videoHoldMs"]-r["visualSettleMs"]/r["motionRate"],r["step"]) for r in z["steps"]))
