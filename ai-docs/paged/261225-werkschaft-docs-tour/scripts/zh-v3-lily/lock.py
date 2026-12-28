"""Build a lock in scratch first. Only install the validated lock in Beat 3."""
from base import *
import copy, shutil

def mini(obj):
    return json.dumps(obj,ensure_ascii=False,separators=(',',':'))

def ms(frame):
    return round(frame*1000/FPS)


# The inline player reads per-scene integer holds ahead of the manifest.
META=re.compile(r'(<i\b[^<>]*?\bdata-step-meta="(\d+)"[^<>]*?\bdata-hold-ms=")(\d+)("[^<>]*>)')
def html_holds(doc):
    sections=list(re.finditer(r'<section [^>]*data-step-base="(\d+)" data-step-end="(\d+)"[^>]*>',doc))
    assert len(sections)==len(man['slots'])==6
    found={}
    for m,slot in zip(sections,man['slots']):
        base,last=map(int,m.groups())
        assert (base,last)==(slot['startStep'],slot['endStep']) and f'id="{slot["id"]}"' in m[0]
        body=doc[m.end():doc.index('</section>',m.end())]
        for t in META.finditer(body):
            j=base+int(t[2])
            assert base<=j<=last and j not in found and src[j]['localStep']==int(t[2])
            found[j]=int(t[3])
    assert list(found)==list(range(76)) and len(META.findall(doc))==76
    return list(found.values())

def lock_holds(doc,m):
    assert html_holds(doc)==[r['defaultHoldMs'] for r in man['steps']]
    rows=iter(m['steps'])
    def replace(t):
        r=next(rows)
        assert int(t[2])==r['localStep']
        return t[1]+str(r['defaultHoldMs'])+t[4]
    return META.sub(replace,doc)

def check_files(path,z,syntax=True):
    doc=load(path/FILES[0])
    assert sha(path/FILES[0])==sha(path/FILES[1])
    m,v=read(path/FILES[2]),read(path/FILES[3])
    assert html_holds(doc)==[x["defaultHoldMs"] for x in m["steps"]]
    assert embedded(doc)==m and sha(path/FILES[3])==m['voiceoverScript']['sha256']
    assert m['voiceoverScript']['markdownSha256']==sha(DECK/'voiceover-script.md')
    total=ms(z['totalFrames'])
    assert total==m['totalMs']==v['stats']['totalHoldMs']==sum(x['defaultHoldMs'] for x in m['steps'])
    assert total==sum(x['totalMs'] for x in m['slots'])==sum(x['totalHoldMs'] for x in v['stats']['perChapter'])
    assert len(m['steps'])==len(v['steps'])==len(z['steps'])==76
    for j,r in enumerate(z['steps']):
        start,stop=map(ms,(r['startFrame'],r['endFrame']))
        slot=next(x for x in m['slots'] if x['startStep']<=j<=x['endStep'])
        for x in (m['steps'][j],v['steps'][j]):
            assert x['step']==j and x['startMs']==start and x['defaultHoldMs']==stop-start
            assert x['zh']==src[j]['zh'] and x['en']==src[j]['en'] and x['tts']==src[j]['tts']
            for k in ('startFrame','frameCount','endFrame','speechStartMs','speechEndMs','motionRate'):
                assert x[k]==r[k]
            assert x['settleMs']==r['visualSettleMs']==m['motion']['settleMs'][j]==slot['settleMs'][j-slot['startStep']]
        for key in ('segments','beats'):
            b=m['scenes'][0][key][j]
            assert b['startMs']==start and b['durationMs']==stop-start and b['step']==j
    r=z['steps'][72]
    assert m['steps'][72]['voiceSync']==v['steps'][72]['voiceSync']==r['voiceSync']
    assert ('return '+mini(r['voiceSync'])+';') in doc
    assert ("'s06-just-ask-finale',"+mini(m['slots'][5]['settleMs'])) in doc
    assert r['motionRate']==1 and r['visualSettleMs']==r['voiceSync']['words'][-1]['atMs']+2180
    assert r['videoHoldMs']-r['visualSettleMs']>=400
    blocks=re.findall(r'<script\b([^>]*)>(.*?)</script>',doc,re.S)
    assert len(blocks)==22 and sum('application/json' in attrs for attrs,_ in blocks)==1
    if syntax:
        for attrs,body in blocks:
            if 'application/json' in attrs:
                assert json.loads(body)==m
            else:
                sp.run(['node','--check','-'],input=body.encode(),check=True)
    return len(blocks)-1

def stage(z,out,syntax=True):
    assert out.resolve().is_relative_to(D)
    m,v=copy.deepcopy(man),copy.deepcopy(script)
    doc=load(DECK/FILES[0])
    total=ms(z['totalFrames'])
    for j,r in enumerate(z['steps']):
        a,b=ms(r['startFrame']),ms(r['endFrame'])
        assert r['nominalHoldMs']==src[j]['defaultHoldMs']
        shared={k:r[k] for k in ('startFrame','frameCount','endFrame','speechStartMs','speechEndMs','motionRate')}
        shared.update(startMs=a,defaultHoldMs=b-a,settleMs=r['visualSettleMs'])
        if j==72:
            shared.update({k:r[k] for k in ('voiceSync','refineMs','sendMs','replyMs')})
        for row in (v['steps'][j],m['steps'][j]):
            row.update(shared)
        m['motion']['settleMs'][j]=r['visualSettleMs']
        for key in ('beats','segments'):
            m['scenes'][0][key][j].update(startMs=a,durationMs=b-a)
    m['totalMs']=v['stats']['totalHoldMs']=total
    m['motion'].update(fps=FPS,totalFrames=z['totalFrames'])
    v['stats'].update(fps=FPS,totalFrames=z['totalFrames'])
    for group in v['stats']['perChapter']:
        rows=v['steps'][group['firstStep']:group['lastStep']+1]
        group['totalHoldMs']=sum(x['defaultHoldMs'] for x in rows)
        group['totalFrames']=sum(x['frameCount'] for x in rows)
    for slot in m['slots']:
        subset=m['steps'][slot['startStep']:slot['endStep']+1]
        slot['totalMs']=sum(x['defaultHoldMs'] for x in subset)
        slot['settleMs']=[x['settleMs'] for x in subset]
    m['note']='共 8 章、76 步、6 个场景。按普通话实录与每秒 30 帧的画面对齐。startFrame 含起始帧，endFrame 不含结束帧。第 72 步的九个短语以实测起点为准，动效与配音均按原速播放。其他步骤的 motionRate 仅调整画面。'
    save(out/FILES[3],v)
    m['voiceoverScript'].update(sha256=sha(out/FILES[3]),markdownSha256=PINS['voiceover-script.md'])
    save(out/FILES[2],m)
    replacements=[(mini(man),mini(m)),
                  ('return '+mini(src[72]['voiceSync'])+';','return '+mini(z['steps'][72]['voiceSync'])+';'),
                  ("'s06-just-ask-finale',"+mini(man['slots'][5]['settleMs']),
                   "'s06-just-ask-finale',"+mini(m['slots'][5]['settleMs']))]
    for old,new in replacements:
        assert doc.count(old)==1
        doc=doc.replace(old,new)
    doc=lock_holds(doc,m)
    for f in FILES[:2]:
        (out/f).parent.mkdir(exist_ok=True,parents=True)
        (out/f).write_text(doc,encoding='utf8')
    return check_files(out,z,syntax)

def install():
    require_lock()
    original()
    z=read(MASTER/SYNC)
    assert z['documentSha256']==DOC and len(z['subtitleTracks'])==3 and 'audio' in z
    n=stage(z,STAGE)
    assert STAGE.stat().st_dev==DECK.stat().st_dev
    original()
    assert not BACKUP.is_symlink()
    for f in FILES:
        dest=BACKUP/f
        assert dest.resolve()==dest
        dest.parent.mkdir(parents=True,exist_ok=True)
        if not dest.exists():
            with dest.open('xb') as stream:
                stream.write((DECK/f).read_bytes())
    assert all(sha(BACKUP/f)==sha(DECK/f)==PINS[f] for f in FILES)
    prepared={}
    for f in FILES:
        p=STAGE/('install-'+f.replace('/','-'))
        shutil.copyfile(STAGE/f,p)
        p.chmod((DECK/f).stat().st_mode&0o777)
        assert sha(p)==sha(STAGE/f)
        prepared[f]=p
    original()
    for f in reversed(FILES):
        assert sha(DECK/f)==PINS[f]
        prepared[f].replace(DECK/f)
    check_files(DECK,z,syntax=False)
    pins={f:sha(DECK/f) for f in PINS}
    save(LOCKED,pins)
    z.update(documentSha256=pins[FILES[0]],sourceHashes=pins,backupHashes={f:PINS[f] for f in FILES})
    save(MASTER/SYNC,z)
    print('Locked',n,'JavaScript blocks checked, mirrored HTML and JSON verified',pins)

if __name__=='__main__':
    if sys.argv[1:]==['install']:
        install()
    else:
        raise SystemExit('install requires an explicit Beat 3 release')
