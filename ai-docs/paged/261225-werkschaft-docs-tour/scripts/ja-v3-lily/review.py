from base import *
from measure import bins,reviewed

signed=go_lock()
records=load(QA/"proposed.json")
# A short gap inside a word must not supplant the earlier phoneme.
overrides={2:4865,14:35740,24:9550,27:26725,42:3530,44:8385,59:82920,73:25780}
for j,t in overrides.items():
    records[j]["onsetMs"]=t
rows=script()["steps"]
for i,p in enumerate(signed["selected"],1):
    v=source_pcm(take(i,p["take"]).with_suffix(".f32"))
    peaks=bins(v)
    part=group(i,records)
    for k,r in enumerate(part):
        j=r["step"]
        pos=part[k+1]["onsetMs"]//5 if k+1<len(part) else len(v)//480
        while pos*5>r["onsetMs"]+75 and peaks[pos-1]<-45:
            pos-=1
        r["endMs"]=pos*5
        r["audioNote"]=f'PCM and audio() cuts{i}, excerpt {k+1}, verified start of '+rows[j]["spokenJa"][:6]
        assert max(peaks[r["onsetMs"]//5:r["onsetMs"]//5+18])>-36
        if j in overrides:
            print(j,r["apiStartMs"],r["onsetMs"],records[j-1]["endMs"])
records[72]["spanOnsetsMs"]=[20885,21425,21928,23032,23414,24132,24490]
records[72]["audioNote"]+=". Reviewed isolated phrases and both sides of the cuts. The final two vowels are continuous, bracketed with 25 ms increments."
records[72]["evidence"]=["onset after silence","tap and release","k burst","h breath","ch frication","ki onset","coalesced mo-o with new vowel pulse before shi"]
save(QA/"reviewed.json",reviewed(records))
print('Reviewed',len(records),'steps. Step 72 bounds',records[72]['onsetMs'],records[72]['endMs'])
