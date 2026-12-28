"""Check the captured 30 fps clock against source audio at sample resolution."""
import sys
from pathlib import Path
sys.path.insert(0,str(Path(__file__).resolve().parent))
from video import *

def dictation(states):
    s=z['steps'][72]
    labels=s['voiceSync']['words']
    marks=[r for r in load(OUTPUT/"chapters/ch08.json")["cues"] if r['step']==72]
    assert len(labels)==len(marks)==11 and len(states)==s["frameCount"]==203
    assert s["motionRate"]==1 and s["startFrame"]==9491 and s["endFrame"]==9694
    assert labels[-1]['atMs']+680==s['refineMs']==s['sendMs']-440==s['replyMs']-700
    assert s['visualSettleMs']==s['replyMs']+800 and s['videoHoldMs']>=s['visualSettleMs']+400
    out=[]
    for n,diag in enumerate(states):
        ms=n*1000/30
        assert diag['global']==n+s['startFrame'] and diag['frame']==n and abs(diag['ms']-ms)<.001
        count=sum(w['atMs']<ms for w in labels)
        assert diag['count']==len(diag['alpha'])==count
        assert diag['cmd']==(s["voiceSync"]["prefix"] if ms<s['sendMs'] else '')
        assert diag['words']==[w['text'] for w in labels[:count]]
        for w,a in zip(labels,diag['alpha']):
            assert a>0 and abs(a-min(1,(ms-w['atMs'])/110))<.0011
        for prop,target in [('refining','refineMs'),('sent','sendMs'),('reply','replyMs')]:
            assert (diag[prop]>0)==(ms>s[target])
        if ms>=s['visualSettleMs']:
            assert diag['reply']==1 and diag['chips']==[1,1]
    for i,(lbl,mark) in enumerate(zip(labels,marks,strict=True)):
        diag=next(d for d in states if d['count']==i+1)
        frame=diag['global']
        delay=frame*SPF-mark['startSample']
        assert lbl['text']==mark['spokenKo'] and lbl['atMs']==mark['atMs']
        assert frame==mark['firstVisibleFrame'] and 0<delay<=SPF and delay==mark['displayDelaySamples']
        assert diag['rect'] and diag['caret']
        out.append(dict(text=lbl['text'],atMs=lbl['atMs'],firstFrame=frame,delaySamples=delay,
                        delayMs=round(delay/48,3),alpha=diag['alpha'][-1]))
    print('Step 72',len(states),'states, first frames',[d['firstFrame'] for d in out])
    print('Onset delays ms',[d['delayMs'] for d in out])
    return out

def precheck():
    report=load(QA/'preflight.json')
    cfg=load(VROOT/'config.json')
    assert report['sha']==cfg['sha']==manifest_deck()['document.html']
    frames=[(int(i),frames_for(int(i))[n]) for i,seq in cfg['preflight'].items() for n in seq]
    assert sorted(frames)==sorted((p['step'],p['frame']) for p in report['images'])
    assert len({z['steps'][s]['chapter'] for s,_ in frames})==8 and (75,POSTER_FRAME) in frames
    dictation(report["dict"])
    fonts=set()
    warnings=[]
    for item in report['images']:
        name=item['filename']
        assert digest(PRE/name)==item['sha']
        for group in item['fonts'].values():
            for font in group:
                if font['glyphCount']>0: fonts.add(font['familyName'])
        for geo in item['geometry']:
            rect=geo['box']
            if geo['text'] in ('질','문'):
                assert geo['size']=='100px'
            if geo.get('bar'):
                if len(geo['rects'])!=1 or geo['rects'][0][2]>geo.get('bar')[0]:
                    warnings.append((name,'usage label',geo))
            for x,y,r,b in geo['rects']:
                if x<0 or r>1280 or y<0 or b>720:
                    warnings.append((name,'viewport',geo))
            if geo['text'] in ('가장 날카로운 리뷰','5시간','문','모두 통과! 릴리스 노트도 쓸까요?'):
                print(name,geo["text"],geo['size'],rect,'parent',geo['parent'],'bar',geo.get('bar'))
    print("CDP platform fonts",sorted(fonts),"Chromium",report["version"])
    print("Geometry findings",warnings)
    save(QA/'layout.json',dict(fonts=sorted(fonts),warnings=warnings,frames=len(frames),sha=report['sha']))
    assert not warnings

def approve():
    precheck()
    h=digest(QA/'preflight.json')
    (QA/'approved-preflight').write_text(h+'\n')
    print('Reviewed PNGs',h)

if __name__=='__main__':
    if sys.argv[1:]==["--listened-and-viewed"]:
        approve()
    else:
        precheck()
