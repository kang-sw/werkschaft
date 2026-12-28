"""One manually gated OpenRouter audition. No edits to the installed chapter files."""
from pathlib import Path
import sys
sys.path.insert(0,str(Path(__file__).resolve().parents[1]))
from base import *
from speak import auth_header
import fcntl, base64, http.client
OUT=HERE/'audition-ch0708'
BACK=HERE/'backup-pre-ch0708-fix'
PROBES={
 'probe3':'四つの等級を覚えていますか？プレイブックが指定するのは、すもおるか、みでぃあむか、らあじか、えっくすらあじか。モデル名は決め打ちしません。',
 'probe2':'プレイブックが指定するのは、スモールかみでぃあむ、ラージかエックスラージのいずれか。クロードやコーデックス、それにジェミニにつなぎます。',
 'probe1':'等級は、スモールかミディアム、ラージかエックスラージのいずれか。クロードやコーデックス、それにジェミニにつなぎます。コミットのグラフに、ウィキのページ。',
}
def prepare(name):
    assert re.fullmatch('probe[123]|ch0[78]-t[4-9]',name)
    i=8 if name.startswith('ch08') else 7
    pl=load(BACK/'raw'/(cname(i)+'.plan.json'))
    assert pl==payload(i,script()['steps'])
    r={'input':pl['input']}
    if name in PROBES:
        r['input']=PROBES[name]
    else:
        chars=load(BACK/'raw'/('ch07-t1.json' if i==7 else 'ch08-t2.json'))
        src=''.join(c['text'] for c in chars)
        assert src==speech_input(i,1 if i==7 else 2,pl['input'])
        updates=load(OUT/(name+'.updates.json'))
        for was,now in updates.items():
            assert src.count(was)==1
            src=src.replace(was,now)
        assert len(src)<370 and (i!=8 or ''.join(SPANS) in src)
        r['input']=src
    assert all(ord(x)>127 for x in r['input'])
    return dict(pl,**r)

def send(name):
    assert not (OUT/'closed.json').exists()
    basehash=load(BACK/'backup-sha256.json')
    assert sha(D/'document.html')==basehash['deck-ja-v3/document.html']
    assert sha(V/SYNC.name)==basehash['video-ja-v3-lily/sync-manifest.json']
    plan=prepare(name)
    reqs=[load(p) for p in OUT.glob('request-*.json')]
    n=len(plan['input'])
    count=sum(x['characters'] for x in reqs)+n
    assert (len(reqs)<8 and count<=3125 and cost(count)<=0.25)
    assert all(x['name']!=name for x in reqs)
    assert not any((OUT/(name+ext)).exists() for ext in ('.mp3','.json','.f32'))
    if name.startswith('probe'):
        assert n<=85 and sum(x['name'].startswith('probe') for x in reqs)<3
    else:
        assert (OUT/'approved-probe.json').is_file()
    conn=http.client.HTTPSConnection('openrouter.ai',timeout=100)
    try:
        head={'Content-Type':'application/json','Authorization':auth_header()}
        rec=dict(name=name,characters=n,plan=plan)
        save(OUT/f'request-{len(reqs)+1:02d}.json',rec,new=True)
        conn.request('POST','/api/v1/audio/speech',json.dumps(plan).encode(),head)
        resp=conn.getresponse()
        if resp.status!=200:
            raise SystemExit(f'HTTP {resp.status}. No automatic retry.')
        obj=json.loads(resp.read())
    finally:
        conn.close()
    mp3=base64.b64decode(obj['audio'],validate=True)
    assert len(mp3)>10000 and (mp3.startswith(b'ID3') or mp3[0]==255)
    chars=[dict(text=c['text'],start=float(c['start']),end=float(c['end'])) for c in obj['characters']]
    assert ''.join(c['text'] for c in chars)==plan['input']
    assert all(0<=c['start']<=c['end']<600 for c in chars)
    save(OUT/(name+'.json'),chars,new=True)
    with (OUT/(name+'.mp3')).open('xb') as h: h.write(mp3)
    print('Call',len(reqs)+1,name,n,'chars, total',count,cost(count),'USD')

def decode(name):
    assert re.fullmatch('probe[123]|ch0[78]-t[4-9]',name)
    mp3=OUT/(name+'.mp3')
    raw=OUT/(name+'.f32')
    ff('-i',mp3,'-map','0:a:0','-ar','48000','-ac','2','-f','f32le',raw)
    a=source_pcm(raw)
    peak=max(map(abs,a))
    stats=dict(name=name,seconds=len(a)/(2*HZ),channels=2,hz=HZ,peakDbfs=db(peak),
               clipSamples=sum(abs(x)>=1 for x in a) if peak>=1 else 0,
               edgeDbfs=[db(max(map(abs,y))) for y in (a[:192],a[-192:])],
               pcmSha256=sha(raw),mp3Sha256=sha(mp3),timestampSha256=sha(OUT/(name+'.json')))
    save(OUT/(name+'.qa.json'),stats)
    (OUT/(name+'.b64')).write_bytes(base64.b64encode(mp3.read_bytes()))
    print(stats)
if __name__=='__main__':
    act,name=sys.argv[1:]
    if act=='GO_AUDITION_CH0708':
        try:
            with (OUT/'api.lock').open('a') as h:
                fcntl.flock(h,fcntl.LOCK_EX|fcntl.LOCK_NB)
                send(name)
        except Exception as e:
            sys.exit('Stopped safely: '+type(e).__name__)
    elif act=='decode':
        decode(name)
    elif act=='plan':
        s=prepare(name)['input']
        print(name,len(s),cost(len(s)),s)
    else: sys.exit('Invalid action')
