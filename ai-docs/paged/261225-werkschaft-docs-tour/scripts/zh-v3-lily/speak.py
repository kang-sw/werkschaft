"""Beat 2 only. One HTTPS request per take, no implicit retries."""
from base import *
import base64, http.client, fcntl

def key_from_grant():
    key=os.environ.get("OPENROUTER_API_KEY","").strip()
    if not key:
        raise RuntimeError("OPENROUTER_API_KEY environment variable is required")
    return key

def validate(take):
    i,t=parse(take)
    original()
    assert not API_CLOSED.exists() and not (D/'GO_LOCK').exists()
    assert GO.is_file() and load(GO).strip()=='GO_API'
    assert not any((RAW/(take+s)).exists() for s in ('.mp3','.json','.sent'))
    req=read(RAW/(tag(i)+'.plan.json'))
    assert req==payload(i)
    used=costs()
    assert used['calls']<LIMIT and used['retries']+(t>1)<=LIMIT-8
    assert t==1 or (RAW/(tag(i)+f'-t{t-1}.sent')).exists()
    if i!=1:
        review=read(QA/'ch01.json')
        assert review['pass'] and parse(review['take'])[0]==1 and review['listening'].strip()
        assert review['mp3Sha256']==sha(RAW/(review['take']+'.mp3'))
    return req

def request(take):
    client=None
    stage='guard'
    try:
        req=validate(take)
        n=len(req['input'])
        body=json.dumps(req).encode()
        stage='credential'
        key=key_from_grant()
        stage='connect'
        client=http.client.HTTPSConnection('openrouter.ai',timeout=120)
        client.connect()
        stage='reserve'
        with (RAW/(take+'.sent')).open('x') as log:
            log.write(str(n))
            log.flush()
            os.fsync(log.fileno())
        stage='send'
        client.request('POST','/api/v1/audio/speech',body,{'Content-Type':'application/json','Authorization':'Bearer '+key})
        del key
        stage='response'
        r=client.getresponse()
        if r.status!=200:
            print(take,'HTTP',r.status,flush=True)
            return False
        stage='decode'
        data=json.loads(r.read())
        mp3=base64.b64decode(data['audio'],validate=True)
        assert len(mp3)>10000 and (mp3.startswith(b'ID3') or mp3[0]==255)
        (RAW/(take+'.mp3')).write_bytes(mp3)
        stage='characters'
        chars=[{k:x[k] for k in ('text','start','end')} for x in data['characters']]
        save(RAW/(take+'.json'),chars)
        verify_chars(parse(take)[0],chars)
        print(take,n,'characters',len(mp3),'bytes',chars[-1]['end'],'seconds',flush=True)
        return True
    except Exception as exc:
        # Never emit request objects, exception bodies, headers or credentials.
        print(take,stage,type(exc).__name__,flush=True)
        return False
    finally:
        if client:
            client.close()

if __name__=='__main__':
    if len(sys.argv)<3 or sys.argv[1]!='GO_API':
        raise SystemExit('Explicit GO_API and take IDs required.')
    with (D/'calls.lock').open('a') as lock:
        fcntl.flock(lock,fcntl.LOCK_EX)
        for take in sys.argv[2:]:
            if not request(take):
                raise SystemExit(1)
        print(costs())
