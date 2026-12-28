from base import *
import base64

def snippet(a,cuts,name,gap=325):
    buf=array.array("f")
    for x,y in cuts:
        buf.extend(a[96*max(0,x):96*y])
        buf.extend(array.array("f",[0])*96*gap)
    wav=ff("-f","f32le","-ar","48000","-ac","2","-i","pipe:0","-ac","1","-ar","24000","-c:a","pcm_s16le","-f","wav","-",feed=buf.tobytes())
    (QA/(name+".b64")).write_bytes(base64.b64encode(wav))

if __name__=="__main__":
    picks=go_lock()["selected"]
    r=load(QA/"proposed.json")
    changes={2:4865,14:35740,24:9560,27:26725,42:3530,44:8385,59:82920,73:25780}
    for j,t in changes.items():
        r[j]["onsetMs"]=t
    for i,p in enumerate(picks,1):
        a=source_pcm(take(i,p["take"]).with_suffix(".f32"))
        cuts=[(x["onsetMs"]-80,x["onsetMs"]+825) for x in group(i,r)]
        snippet(a,cuts,"cuts"+str(i),215)
        if i==3:
            print("24 envelope 10ms")
            for j in range(8600,9900,100):
                print(j,*[round(db(max(map(abs,a[96*t:96*(t+10)])))) for t in range(j,j+100,10)])
    ticks=[20885,21420,21923,23032,23410,24132,24464,25150]
    snippet(a,list(zip(ticks,ticks[1:])),"phrases")
    snippet(a,[(t-300,t) for t in ticks[1:-1]],"before")
    snippet(a,[(t,t+300) for t in ticks[1:-1]],"after")
