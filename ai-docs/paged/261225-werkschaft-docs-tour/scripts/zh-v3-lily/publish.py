"""Beat 3 delivery. Audio, captions and manifests only."""
from base import *
import wave,shutil
from lock import check_files
from master import pcm_count,ebu
from subtitles import COMPANION,aligned,english_cues,contents

def stamp(text):
    h,m,s,ms=map(int,re.split('[:,.]',text))
    return ((h*60+m)*60+s)*1000+ms

def parse_cues(path):
    vtt=path.suffix=='.vtt'
    parts=load(path).strip().split('\n\n')
    if vtt:
        assert parts.pop(0)=='WEBVTT'
    cues=[]
    for n,block in enumerate(parts,1):
        lines=block.splitlines()
        if not vtt:
            assert lines.pop(0)==str(n)
        a,b=map(stamp,lines.pop(0).split(' --> '))
        assert a<b and len(lines) in (1,2) and (not cues or cues[-1][1]<=a)
        cues.append((a,b,'\n'.join(lines)))
    return cues

def check_captions(z,out,companion):
    chinese=['\n'.join(c['lines']) for c in caps['captions']]
    expected=[aligned(z,chinese),english_cues(z,out),aligned(z,contents('ko'))]
    assert [t['default'] for t in z['subtitleTracks']]==[True,False,False]
    for t,reference in zip(z['subtitleTracks'],expected,strict=True):
        assert parse_cues(out/t['srt'])==parse_cues(out/t['vtt'])==reference
        assert t['cues']==len(reference)
    assert parse_cues(companion/COMPANION)==aligned(english,chinese)

def artifacts(z):
    names=[WAV,AAC]
    for c in z['chapters']:
        names.extend((c['wordFile'],c['audioFile']))
    for t in z['subtitleTracks']:
        names.extend((t['srt'],t['vtt']))
    assert len(set(names))==24
    return names

def validate(z):
    require_lock()
    assert z['sourceHashes']==read(LOCKED)=={f:sha(DECK/f) for f in PINS}
    assert all(sha(BACKUP/f)==PINS[f] for f in FILES) and sha(EN/SYNC)==EN_HASH
    check_files(DECK,z,syntax=False)
    assert z['api']==read(API_CLOSED)['api']==costs()
    assert z['characters']==1521 and len(z['steps'])==76 and len(z['chapters'])==8
    assert z['fps']==30 and z['audioRate']==48000 and z['samplesPerFrame']==1600
    assert pcm_count(MASTER/WAV)==z['totalFrames']*SPF==z['audio']['samples']
    assert int(probe(MASTER/AAC)[0]['duration_ts'])==z['audio']['samples']
    with wave.open(str(MASTER/WAV),'rb') as f:
        for i,c in enumerate(z['chapters'],1):
            chapter=MASTER/c['audioFile']
            assert c['normalization']=='linear' and c['tempo']==1.0
            assert c['startFrame']*SPF==f.tell()
            assert c['frameCount']*SPF==c['audioSamples']==pcm_count(chapter)
            with wave.open(str(chapter),'rb') as g:
                while data:=g.readframes(HZ):
                    assert data==f.readframes(len(data)//6)
            assert f.tell()==c['endFrame']*SPF
            data=read(MASTER/c['wordFile'])
            verify_chars(i,data['sourceCharacters'])
            assert data['timeScale']==1.0
            assert ''.join(w['text'] for w in data['words'])==payload(i)['input']
            source_end=(c['endFrame']*SPF-c['tailSamples'])/48
            assert max(w['endMs'] for w in data['words'])<=round(source_end)
            assert not c['pauseEdits'] or (i==8 and len(c['pauseEdits'])==1)
        assert f.tell()==f.getnframes()
    for name,key in [(WAV,'masterWavEbuLufsTruePeakLra'),(AAC,'aacEbuLufsTruePeakLra')]:
        result=ebu(MASTER/name)
        assert z['audio'][key]==result and result[0]==-16.0 and result[1]<=-2.3
    r=z['steps'][72]
    assert r['motionRate']==1 and r['videoHoldMs']-r['visualSettleMs']>=400
    assert r['voiceSync']['words'][-1]['atMs']+680==r['refineMs']==r['sendMs']-440==r['replyMs']-700
    for w,ms,frame in zip(r['voiceSync']['words'],r['measuredSourceOnsetsMs'],r['wordAppearanceFrames'],strict=True):
        delta=frame*SPF-(z['chapters'][7]['voiceOffsetSamples']+ms*48)
        assert 0<delta<=SPF and frame==r['startFrame']+w['atMs']*48//SPF+1
    check_captions(z,MASTER,D/'en-v3-subtitles')
    print('Verified 8 PCM chapters, complete AAC, 9 onsets, 7 caption files')

def publish():
    z=read(MASTER/SYNC)
    validate(z)
    paths=artifacts(z)
    companion=D/'en-v3-subtitles'/COMPANION
    z['artifactHashes']={f:sha(MASTER/f) for f in paths}
    save(MASTER/SYNC,z)
    paths.append(SYNC)
    assert V.resolve()==V
    for f in paths:
        assert (MASTER/f).resolve()==MASTER/f and (V/f).resolve()==V/f
        assert not (V/f).exists() or sha(V/f)==sha(MASTER/f)
    for f in paths:
        target=V/f
        target.parent.mkdir(parents=True,exist_ok=True)
        if not target.exists():
            with (MASTER/f).open('rb') as src_file,target.open('xb') as dest:
                shutil.copyfileobj(src_file,dest)
        assert sha(target)==sha(MASTER/f)
    check_captions(z,V,companion.parent)
    assert sha(EN/SYNC)==EN_HASH
    report=dict(frames=z['totalFrames'],seconds=z['durationSeconds'],source=z['sourceHashes'],audio=z['audio'],
                subtitles=z['subtitleTracks'],step72=z['steps'][72],api=z['api'],hashes=z['artifactHashes'],
                companionSha256=sha(companion),syncSha256=sha(V/SYNC))
    save(D/'stage1-report.json',report)
    print('STAGE1_COMPLETE',json.dumps(report,ensure_ascii=False))

if __name__=='__main__':
    if sys.argv[1:]==['deliver']:
        publish()
    else:
        raise SystemExit('deliver requires a verified Beat 3 master')
