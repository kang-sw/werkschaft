"""Prepare all eight unmodified chapter requests, without importing speak.py."""
from base import *
from collections import Counter

def audit():
    original()
    doc=load(DECK/FILES[0])
    assert embedded(doc)==man
    assert len(src)==len(man['steps'])==len(english['steps'])==len(caps['captions'])==76
    assert english['documentSha256']==caps['source']['documentSha256']==script['source']['documentSha256']
    assert english['api']['model']==MODEL and english['api']['usdPerThousandCharacters']==0.08
    # This deck's pre-TTS link is the Markdown digest. Lock both digests explicitly.
    assert man['voiceoverScript']['sha256']==PINS['voiceover-script.md']
    assert man['voiceoverScript']['voice']==script['voice']
    assert [script['voice'][k] for k in ('name','languageCode','language','model','speed')]==['lily','zh','zh-Hans',MODEL,1.0]
    assert man['totalMs']==sum(x['defaultHoldMs'] for x in src)==263250
    assert src[72]['voiceSync']==man['steps'][72]['voiceSync']
    assert [x['text'] for x in src[72]['voiceSync']['words']]==SPANS==re.findall('<span class="wd6">(.*?)</span>',doc)
    assert '“'+''.join(SPANS)+'”'==src[72]['tts']==src[72]['zh']
    assert 'REF=AT[NW-1]+680,SND=REF+440,REP=SND+260' in doc
    md=load(DECK/'voiceover-script.md')
    for j,s in enumerate(src):
        r=man['steps'][j]
        assert s['index']==s['step']==r['step']==j
        for k in ('id','chapter','localStep','zh','tts','en','defaultHoldMs','ttsCharCount'):
            assert s[k]==r[k],(j,k)
        for lang in ('en','ko'):
            assert s[lang]==english['steps'][j][lang]
        for section in ('beats','segments'):
            row=man['scenes'][0][section][j]
            assert row['step']==j and row['zh']==s['zh'] and row['en']==s['en']
        cap=caps['captions'][j]
        assert cap['index']==j and cap['id']==s['id'] and cap['chapter']==s['chapter']
        assert s['zh']==cap['zh']==''.join(cap['lines']) and s['zh'] in md
        assert s['ttsCharCount']==len(s['tts']) and s['charCount']==len(s['zh'])
        assert s['settleMs']==man['motion']['settleMs'][j]
    assert all(x in src[65]['tts'] for x in ('三十五天','八百二十七亿 Token','百分之九十五点三'))
    assert '“okay”' in src[24]['tts'] and 'extra large' in src[60]['tts']
    rows=[]; latin=Counter()
    for i,c in enumerate(script['stats']['perChapter'],1):
        req=payload(i);text=req['input']
        assert (c['firstStep'],c['lastStep'])==(STARTS[i-1],STARTS[i]-1)
        assert all(src[j]['chapter']==c['chapter'] for j in step_range(i))
        assert not re.search(r'[$/%×\d＄／％]', text)
        assert re.fullmatch(r'[\u4e00-\u9fffA-Za-z ，。？：“”、…]+',text)
        assert len(text)==c['totalTtsChars']
        latin.update(re.findall('[A-Za-z]+',text))
        row=dict(id=tag(i),chapter=c['chapter'],steps=[c['firstStep'],c['lastStep']],characters=len(text),
                 estimatedUsd=dollar(len(text)),inputSha256=hashlib.sha256(text.encode()).hexdigest())
        rows.append(row)
        save(RAW/(tag(i)+'.plan.json'),req)
        print(row)
    assert len(rows)==8 and [x['characters'] for x in rows]==[157,69,241,161,104,349,250,190]
    assert latin==Counter('Token Token okay Werkschaft small medium large extra large Claude Codex Gemini Werkschaft Werkschaft Token Wiki Werkschaft Werkschaft'.split())
    total=sum(x['characters'] for x in rows)
    assert total==script['stats']['totalTtsChars']==1521
    worst=total+(LIMIT-8)*max(x['characters'] for x in rows)
    summary=dict(inputs=PINS,englishSync=EN_HASH,chapters=rows,unexpanded=0,latin=dict(latin),
                 firstPassChars=total,estimatedUsd=dollar(total),priceSource='English v3 sync-manifest.json',
                 maxCalls=LIMIT,maxChars=worst,maxEstimatedUsd=dollar(worst))
    save(D/'design.json',summary)
    print('Latin',dict(latin),'Total',total,dollar(total),'Cap',LIMIT,worst,dollar(worst))
    return summary

if __name__=='__main__':
    audit()
