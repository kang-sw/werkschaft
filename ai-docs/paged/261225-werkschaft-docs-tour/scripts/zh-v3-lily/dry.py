"""Scratch-only rehearsal with synthetic timestamps. No API, auth, media or deck writes."""
from base import *
import design, timing, subtitles, lock, publish

def rehearsal():
    assert not GO.exists() and not (D/'GO_LOCK').exists() and not API_CLOSED.exists() and not list(RAW.glob('*.sent'))
    for p in D.glob('*.py'):
        compile(p.read_text(),str(p),'exec')
        if p.name!='speak.py':
            assert ('.'+'env') not in p.read_text(), p.name
    design.audit()
    assert all(payload(i)==read(RAW/(tag(i)+'.plan.json')) for i in range(1,9))
    out=D/'mock'
    frame=0
    z=dict(steps=[],chapters=[])
    for i in range(1,9):
        text=payload(i)['input']
        stamps=[dict(text=x,start=n*.18,end=(n+1)*.18) for n,x in enumerate(text)]
        pos=timing.positions(i)
        marks={'steps':{str(j):p*180+40 for j,p in pos.items()}}
        if i==8:
            marks['spans']=[(pos[72]+a)*180+25 for a in timing.span_offsets()]
            marks['steps']['72']=marks['spans'][0]
            marks['pauseAtMs']=marks['steps']['73']-220
        rows,words,base,splice,gap,end=timing.schedule(i,frame,len(text)*8640-3840,stamps,marks)
        assert words[-1]['clampedToSourceEnd'] and ((gap>0)==(i==8))
        assert rows[0]['startFrame']==frame
        z['steps'].extend(rows)
        word_file=f'chapters/{tag(i)}.json'
        z['chapters'].append(dict(firstStep=STARTS[i-1],lastStep=STARTS[i]-1,wordFile=word_file))
        save(out/word_file,dict(words=words))
        frame=end
    z.update(totalFrames=frame)
    assert frame*SPF%1024==0
    assert all(a['endFrame']==b['startFrame'] for a,b in zip(z['steps'],z['steps'][1:]))
    assert len(timing.extend(bytes(1600*8),800,SPF)[0])==3200*8
    print('Mock audio timeline verified',len(z['steps']),'steps',len(z['steps'][72]['wordAppearanceFrames']),'dictated phrases')
    print('Mock subtitle tracks',subtitles.build(z,out,out/'en-v3-subtitles'))
    publish.check_captions(z,out,out/'en-v3-subtitles')
    print('All seven scratch subtitle files round-trip with exact cue text, line breaks and times')
    blocks=lock.stage(z,out/'lock',syntax=False)
    print('Mock four-file lock mirrors match, JS blocks located',blocks)
    design.original()
    assert len(read(out/'lock/voiceover-script.json')['steps'])==76
    assert not (out/'en-v3-subtitles'/subtitles.COMPANION).with_suffix('.srt').exists()
    assert not list(RAW.glob('*.sent')) and not V.exists() and not BACKUP.exists()
    print('DRY_OK',len(list(D.glob('*.py'))),'scripts, 0 requests, source digests unchanged')

if __name__=='__main__':
    rehearsal()
