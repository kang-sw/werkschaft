"""Beat 2 ONLY. Explicit GO_API, one chapter per invocation. Retry decisions are manual."""
from base import *
import base64
import fcntl
import http.client

def auth_header():
    key=os.environ.get("OPENROUTER_API_KEY","").strip()
    if not key:
        raise RuntimeError("OPENROUTER_API_KEY environment variable is required")
    return "Bearer "+key

def request(i,t):
    baseline()
    assert not MARK.exists()
    pl=payload(i,script()["steps"])
    assert pl==load(RAW/(cname(i)+".plan.json"))
    pl["input"]=speech_input(i,t,pl["input"])
    if i!=1:
        assert load(QA/"ch01.json")["passed"] is True,"Listen to ch01 first"
    dest=take(i,t)
    assert not any(RAW.glob(dest.name+".*"))
    records=ledger()
    assert len(records)<CAP
    assert t==1+sum(c["chapter"]==i for c in records)
    assert len(records)+1+len(set(range(1,9))-{i}-{c["chapter"] for c in records})<=CAP
    conn=http.client.HTTPSConnection("openrouter.ai",timeout=120)
    try:
        head={"Content-Type":"application/json","Authorization":auth_header()}
        # Reserve durably before POST. All attempts, including timeouts, consume a slot.
        detail=dict(chapter=i,take=t,characters=len(pl["input"]))
        save(RAW/f"request-{len(records)+1:02d}.json",detail,new=True)
        conn.request("POST","/api/v1/audio/speech",json.dumps(pl).encode(),head)
        response=conn.getresponse()
        if response.status!=200:
            raise SystemExit(f"{dest.name} HTTP {response.status}. No automatic retry.")
        obj=json.loads(response.read())
    finally:
        conn.close()
    data=base64.b64decode(obj["audio"],validate=True)
    assert len(data)>10000 and (data.startswith(b"ID3") or data[0]==255)
    chars=[dict(text=c["text"],start=float(c["start"]),end=float(c["end"])) for c in obj["characters"]]
    assert "".join(c["text"] for c in chars)==pl["input"]
    assert all(len(c["text"])==1 and 0<=c["start"]<=c["end"]<600 for c in chars)
    with dest.with_suffix(".mp3").open("xb") as h:
        h.write(data)
    save(dest.with_suffix(".json"),chars,new=True)
    print(dest.name,len(chars),"characters",len(data),"bytes",len(records)+1,"of",CAP)

if __name__=="__main__":
    if len(sys.argv)!=4 or sys.argv[1]!="GO_API" or MARK.exists():
        sys.exit("API phase closed or GO_API and chapter/take missing")
    try:
        with (HERE/"api.lock").open("a") as h:
            fcntl.flock(h,fcntl.LOCK_EX|fcntl.LOCK_NB)
            request(int(sys.argv[2]),int(sys.argv[3]))
    except Exception as exc:
        sys.exit("Request stopped safely ("+type(exc).__name__+"). Check the request count before retrying.")
