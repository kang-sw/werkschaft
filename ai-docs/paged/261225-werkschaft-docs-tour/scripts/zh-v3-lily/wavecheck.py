"""Offline PCM onset inspection. Measurements stay in original take milliseconds."""
from base import *
from decode import listen
import array

def source(i):
    q=read(API_CLOSED)['selected'][i-1]
    t=q['take']
    assert parse(t)[0]==i and q['pass']
    raw,stamp=RAW/(t+'.raw'),RAW/(t+'.json')
    assert sha(raw)==q['pcmSha256'] and sha(stamp)==q['timestampSha256']
    pcm=raw.read_bytes()
    chars=read(stamp)
    verify_chars(i,chars)
    assert len(pcm)==8*q['pcmFrames']
    return t,pcm,chars

def positions(i):
    p=0; indexes={}
    for j in step_range(i):
        indexes[j]=p
        p+=len(src[j]['tts'])
    assert p==len(payload(i)['input'])
    return indexes

def span_offsets():
    at=1
    for span in SPANS:
        assert src[72]['tts'][at:].startswith(span)
        yield at
        at+=len(span)
    assert at==len(src[72]['tts'])-1

def envelope(pcm):
    mono=array.array('f',pcm)[::2]
    return [max(map(abs,mono[j:j+48])) for j in range(0,len(mono),48)]

def attacks(env,anchor):
    # Require a sustained rise after a quiet passage. Continuous syllables
    # are reviewed using the local spectrum and listening slices below.
    start=max(0,anchor-330)
    stop=min(len(env)-10,anchor+330)
    candidates=[]
    for k in range(start,stop):
        if env[k]<0.0035 or max(env[max(0,k-22):k],default=0)>=0.0035:
            continue
        if sum(x>=.0035 for x in env[k:k+14])<6:
            continue
        if max(env[k:k+42])<.012:
            continue
        candidates.append(k)
    return candidates

def survey():
    proposed={};reports=[]
    for i in range(1,9):
        t,pcm,chars=source(i)
        env=envelope(pcm)
        idx=positions(i)
        for j,p in idx.items():
            # Ignore an opening quote when looking up the reference syllable.
            skip=int(src[j]['tts'][0]=='“')
            ref=round(chars[p+skip]['start']*1000)
            candidates=attacks(env,ref)
            near=min(candidates,key=lambda a:abs(a-ref)) if candidates else ref
            best=near if abs(near-ref)<155 or j==STARTS[i-1] else ref
            proposed[j]=best
            row=dict(step=j,take=t,apiMs=ref,attackMs=candidates,proposalMs=best,deltaMs=best-ref)
            reports.append(row)
            print(j,src[j]['tts'][:7],ref,candidates,best,best-ref)
    p=idx[72]
    spans=[round(chars[p+k]['start']*1000) for k in span_offsets()]
    print('Reference spans',list(zip(SPANS,spans)))
    print('Step 72 character start/end ms',[(x['text'],round(x['start']*1000),round(x['end']*1000)) for x in chars[p:idx[73]]])
    lo=spans[-1];hi=proposed[73]
    quiet=[(max(env[k-10:k+10]),k) for k in range(lo+100,hi-30)]
    if quiet:
        peak,k=min(quiet,key=lambda x:(x[0],abs(x[1]-(hi-200))))
        print('Quietest 20 ms',k,db(peak))
    save(QA/'attack-survey.json',reports)
    save(QA/'proposed.json',dict(steps=proposed,spans=spans,pauseAtMs=None,reviewed=False,spanNotes=[]))
    listen(t,pcm,max(0,spans[0]-1100),min(len(env)-1,hi+1000),'request')

def inspect(i,a,b,window=5):
    t,pcm,chars=source(i)
    x=array.array('f',pcm)[::2]
    assert 0<=a<b<=len(x)/48 and 1<=window<=20
    print(t,'peak/RMS/first-difference RMS dBFS',window,'ms windows')
    stamps={round(c['start']*1000):c['text'] for c in chars}
    for j in range(a,b,window*10):
        line=[]
        for m in range(j,min(b,j+window*10),window):
            y=x[m*48:(m+window)*48]
            rms=math.sqrt(sum(v*v for v in y)/len(y))
            high=math.sqrt(sum((v-u)**2 for v,u in zip(y,y[1:]))/len(y))
            line.append('%3d/%3d/%3d'%(db(max(map(abs,y))),db(rms),db(high)))
        print(j,' '.join(line),[(n,c) for n,c in stamps.items() if j<=n<j+window*10])

def slices():
    t,pcm,_=source(8)
    o=read(QA/'onsets.json')
    boundaries=o['spans']+[o['steps']['73']]
    assert len(boundaries)==10 and boundaries[0]==o['steps']['72']
    for prefix,name in [(0,'spans'),(100,'span-leads')]:
        clips=[pcm[(a-prefix)*384:b*384] for a,b in zip(boundaries,boundaries[1:])]
        listen(t,(b'\0'*(384*290)).join(clips),name=name)

if __name__=='__main__':
    require_lock()
    action,*args=sys.argv[1:]
    if action=='survey':
        survey()
    elif action=='inspect':
        inspect(*map(int,args))
    elif action=='slices':
        slices()
    else:
        raise SystemExit('survey, inspect or slices')
