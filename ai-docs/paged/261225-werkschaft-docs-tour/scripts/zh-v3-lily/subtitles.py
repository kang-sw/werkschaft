"""Verbatim caption copy. All subtitle times come from the target narration."""
from base import *
import unicodedata

COMPANION='werkschaft-tour-en-zh-Hans.vtt'
# Short English phrases joined in the approved EN v3 track.
GROUPS={0:1,2:4,5:6,17:18,41:43}
# Chinese anchors for intra-step splits in the 93 English cues.
SPLITS={10:['信息太多'],11:['输入是十倍'],25:['两件事'],33:['同样的工作'],34:['再按任务'],
        35:['选模型'],36:['要把每条'],37:['光靠手动'],39:['这就是'],46:['独立检查'],49:['主智能体'],
        51:['主智能体'],52:['主智能体'],53:['今天'],54:['你拿到'],56:['与此同时'],57:['在八百行'],
        58:['待答的问题','旁边就是'],60:['small'],62:['几周就会变'],65:['三十五天','缓存命中率'],73:['后续跟进']}

def clock(ms,sep):
    s,ms=divmod(ms,1000)
    m,s=divmod(s,60)
    h,m=divmod(m,60)
    return f'{h:02}:{m:02}:{s:02}{sep}{ms:03}'

def contents(lang):
    path=EN/('werkschaft-tour-en-'+lang+'.vtt')
    blocks=load(path).strip().split('\n\n')
    assert blocks[0]=='WEBVTT'
    cues=[block.split('\n',1)[1] for block in blocks[1:]]
    assert ' '.join(x.replace('\n',' ') for x in cues)==' '.join(s[lang] for s in english['steps'])
    return cues

def aligned(z,lines):
    assert len(z['steps'])==len(lines)==76
    return [(r['speechStartMs'],r['speechEndMs'],line) for r,line in zip(z['steps'],lines)]

def english_cues(z,out):
    track=contents('en')
    result=[]
    skip=-1
    for ch in z['chapters']:
        words=read(out/ch['wordFile'])['words']
        for j in range(ch['firstStep'],ch['lastStep']+1):
            if j<=skip:
                continue
            skip=GROUPS.get(j,j)
            chars=[w for w in words if w['step']==j]
            text=src[j]['tts']
            assert ''.join(w['text'] for w in chars)==text
            pts=[z['steps'][j]['speechStartMs']]
            pts.extend(chars[text.index(x)]['startMs'] for x in SPLITS.get(j,[]))
            pts.append(z['steps'][skip]['speechEndMs'])
            lines=track[len(result):len(result)+len(pts)-1]
            assert ' '.join(t.replace('\n',' ') for t in lines)==' '.join(x['en'] for x in src[j:skip+1]),j
            result.extend(zip(pts,pts[1:],lines))
    assert len(result)==len(track)==93
    return result

def render(cues,path,lang,srt=True):
    assert path.resolve().is_relative_to(D)
    path.parent.mkdir(exist_ok=True,parents=True)
    entries=[];web=[];prev=0
    for i,(a,b,x) in enumerate(cues,1):
        assert prev<=a<b and x.strip() and '-->' not in x and x.count('\n')<=1,(i,a,b,x)
        prev=b
        for line in x.splitlines():
            if lang=='zh-Hans':
                assert sum(2 if unicodedata.east_asian_width(c) in 'WF' else 1 for c in line)<=48,line
            else:
                assert len(line)<=42,line
        entries.append(f"{i}\n{clock(a,',')} --> {clock(b,',')}\n{x}\n\n")
        web.append(f"{clock(a,'.')} --> {clock(b,'.')}\n{x}\n\n")
    if srt:
        path.with_suffix('.srt').write_text(''.join(entries),encoding='utf8')
    path.with_suffix('.vtt').write_text('WEBVTT\n\n'+''.join(web),encoding='utf8')
    return dict(language={'zh-Hans':'zho','en':'eng','ko':'kor'}[lang],locale=lang,default=lang=='zh-Hans',
                cues=len(cues),minMs=min(b-a for a,b,x in cues),maxMs=max(b-a for a,b,x in cues),
                srt=path.with_suffix('.srt').name,vtt=path.with_suffix('.vtt').name)

def build(z,out,companion):
    assert sha(EN/SYNC)==EN_HASH and caps['source']['documentSha256']==english['documentSha256']
    zh=['\n'.join(x['lines']) for x in caps['captions']]
    ko=contents('ko')
    for j,r in enumerate(z['steps']):
        assert r['step']==english['steps'][j]['step']==caps['captions'][j]['index']==j
        assert zh[j].replace('\n','')==r['zh']
        assert ko[j].replace('\n',' ')==r['ko']==english['steps'][j]['ko']
    tracks={'zh-Hans':aligned(z,zh),'en':english_cues(z,out),'ko':aligned(z,ko)}
    z['subtitleTracks']=[render(cues,out/('werkschaft-tour-zh-Hans-'+lang),lang) for lang,cues in tracks.items()]
    z['captionTiming']='Chinese and Korean cues follow each Mandarin step. Original English v3 cues use the corresponding Mandarin step or phrase boundaries.'
    render(aligned(english,zh),companion/COMPANION,'zh-Hans',srt=False)
    return z['subtitleTracks']

if __name__=='__main__':
    require_lock()
    z=read(MASTER/SYNC)
    print(build(z,MASTER,D/'en-v3-subtitles'))
    save(MASTER/SYNC,z)
