"""Decode untouched audio and prepare listening copies. No credentials."""
from base import *
import array, base64, fcntl, wave

def listen(take,pcm,start=0,end=None,name=None):
    n=len(pcm)//8
    stop=n if end is None else end*48
    assert 0<=start*48<stop<=n
    name=name or take
    assert re.fullmatch('[A-Za-z0-9-]+',name)
    QA.mkdir(exist_ok=True)
    wav=QA/(name+'.wav')
    ff('-f','f32le','-ar','48000','-ac','2','-i','pipe:0','-ar','16000','-ac','1','-c:a','pcm_s16le',wav,feed=pcm[start*384:stop*8])
    with wave.open(str(wav)) as w:
        assert w.getframerate()==16000 and abs(w.getnframes()*3-(stop-start*48))<=3
    (QA/(name+'.b64')).write_bytes(base64.b64encode(wav.read_bytes()))
    print(name,round((stop-start*48)/48000,4),'s listening copy')

def decode(take):
    i,_=parse(take)
    src=RAW/(take+'.mp3')
    stamps=RAW/(take+'.json')
    chars=read(stamps)
    verify_chars(i,chars)
    pcm=ff('-i',src,'-map','0:a:0','-af','aresample=48000,aformat=channel_layouts=stereo',
           '-ar','48000','-ac','2','-f','f32le','-')
    assert len(pcm)%8==0 and len(pcm)>384000
    raw=RAW/(take+'.raw')
    raw.write_bytes(pcm)
    samples=array.array('f',pcm)
    def peak(x):
        return db(max(map(abs,x)))
    n=len(pcm)//8
    info=dict(take=take,mp3Sha256=sha(src),pcmSha256=sha(raw),timestampSha256=sha(stamps),
              pcmFrames=n,seconds=n/48000,channels=2,rate=48000,characters=len(chars),
              providerEndOverrunMs=round(chars[-1]['end']*1000-n/48,3),
              peakDbfs=peak(samples),open2msDbfs=peak(samples[:192]),tail2msDbfs=peak(samples[-192:]),
              clippedSamples=sum(1 for x in samples if abs(x)>=1))
    listen(take,pcm)
    save(QA/(take+'.json'),info)
    print(info,flush=True)

def accept(take,note):
    assert GO.exists() and not API_CLOSED.exists() and note.strip()
    i,_=parse(take)
    info=read(QA/(take+'.json'))
    assert info['take']==take and info['clippedSamples']==0 and info['pcmSha256']==sha(RAW/(take+'.raw'))
    info.update({'listening':note,'pass':True})
    save(QA/(tag(i)+'.json'),info)
    print('listening pass',take,note)

def close():
    with (D/'calls.lock').open('a') as lock:
        fcntl.flock(lock,fcntl.LOCK_EX)
        assert not API_CLOSED.exists() and GO.is_file()
        reviews=[read(QA/(tag(i)+'.json')) for i in range(1,9)]
        for i,q in enumerate(reviews,1):
            take=q['take']
            assert parse(take)[0]==i and q['pass'] and q['listening']
            assert q['pcmSha256']==sha(RAW/(take+'.raw')) and q['timestampSha256']==sha(RAW/(take+'.json'))
            assert q['mp3Sha256']==sha(RAW/(take+'.mp3')) and take in costs()['attempts']
        save(API_CLOSED,dict(api=costs(),selected=reviews))
        GO.rename(D/'GO_API.closed')
        print('API_DONE',costs())
        for q in reviews:
            print(q['take'],q['seconds'],q['listening'])

if __name__=='__main__':
    cmd,*args=sys.argv[1:]
    if cmd=='decode':
        for t in args:
            decode(t)
    elif cmd=='listen':
        t,a,b,name=args
        parse(t)
        listen(t,(RAW/(t+'.raw')).read_bytes(),int(a),int(b),name)
    elif cmd=='accept':
        accept(*args)
    elif cmd=='close':
        close()
    else:
        raise SystemExit('Expected decode, listen, accept or close.')
