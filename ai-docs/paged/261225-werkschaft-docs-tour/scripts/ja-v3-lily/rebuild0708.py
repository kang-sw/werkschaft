"""Second pass, constrained to the two approved chapters. Offline only."""
from base import *
import base64, wave, io
import measure, timing, lock, master, subtitles, publish
OLD=HERE/'backup-pre-ch0708-fix'
WORK=HERE/'fix0708'
OUT=WORK/'master'
OUTQA=WORK/'qa'
DECK=WORK/'lock'
AUD=HERE/'audition-ch0708'
PICKS={7:6,8:4}
BASE=load(HERE/'stage1-report.json')
SRC=load(SYNC)
def stem(i,t):
    if i in PICKS:
        assert t==PICKS[i]
        return AUD/f'ch{i:02d}-t{t}'
    return take(i,t)
def backup():
    assert sha(SYNC)==BASE['files'][SYNC.name]
    assert sha(V/SYNC.name)==sha(OLD/V.name/SYNC.name)
    for f,h in BASE['deck'].items():
        assert sha(D/f)==h and sha(B/f)==load(HERE/'inputs.json')['deck-ja-v3/'+f]
    assert sha(COMPANION)==BASE['companionSha256']=='89de6f7744733bb7c69416082b0694cf6381e8c9bdea139ebb1b9789570351f6'
    for f,h in BASE['files'].items():
        assert sha(MASTER/f)==h
        if f!=SYNC.name: assert sha(V/f)==h
    if not (OLD/'lock-inputs.json').exists():
        paths={}
        for p in [*(D/f for f in LOCKFILES),*V.rglob('*'),*HERE.glob('*.py'),*HERE.glob('*.mjs'),*HERE.glob('*.js'),HERE/'stage1-report.json',SYNC,HERE/'stage2/stage2-report.json']:
            if not p.is_file(): continue
            key=str(p.relative_to(T)) if p.is_relative_to(T) else 'source/'+str(p.relative_to(HERE))
            dest=OLD/key
            dest.parent.mkdir(exist_ok=True,parents=True)
            if not dest.exists(): shutil.copy2(p,dest)
            paths[key]=sha(p)
            assert sha(dest)==paths[key]
        save(OLD/'lock-inputs.json',paths,new=True)
    for k in [OUT/'chapters',OUTQA,DECK/'preview']: k.mkdir(parents=True,exist_ok=True)
    for c in SRC['chapters'][:6]:
        for key in ['characterFile','audioFile']:
            f=c[key]
            if not (OUT/f).exists(): os.link(MASTER/f,OUT/f)
            assert sha(OUT/f)==BASE['files'][f]
def source():
    s=load(B/'voiceover-script.json')
    sign=load(MARK)
    extra=[load(x) for x in sorted(AUD.glob('request-*.json'))]
    count=sum(x['characters'] for x in extra)
    assert len(extra)==7 and count==1498
    for i,t in PICKS.items():
        p=stem(i,t)
        rec=load(p.with_suffix('.qa.json'))
        assert rec['clipSamples']==0
        chars=load(p.with_suffix('.json'))
        src=''.join(c['text'] for c in chars)
        assert src==next(x['plan']['input'] for x in extra if x['name']==p.name)
        n=p.with_suffix('.f32').stat().st_size//8
        assert sha(p.with_suffix('.f32'))==rec['pcmSha256'] and n==round(rec['seconds']*HZ)
        assert sha(p.with_suffix('.json'))==rec['timestampSha256']
        assert sha(p.with_suffix('.mp3'))==rec['mp3Sha256']
        rec.update(chapter=i,take=t,characters=len(chars),samples=n,passed=True,review=(
         'Japanese tiers and providers, correct 利用枠 and product name.' if i==7 else
         'Japanese commit graph, Wiki, both product names and all seven dictation spans.'),timestampsSha256=rec['timestampSha256'])
        sign['selected'][i-1]=rec
        part=group(i,s['steps'])
        changes=load(p.with_suffix('.updates.json'))
        for a,b in changes.items():
            row,=[r for r in part if a in r['spokenJa']]
            row['spokenJa']=row['spokenJa'].replace(a,b)
            row['spokenCharCount']=len(row['spokenJa'])
        assert katakana(src)==katakana(''.join(r['spokenJa'] for r in part))
        s['stats']['perChapter'][i-1]['totalCharsSpokenJa']=len(chars)
    sign['selectedCharacters']=s['stats']['totalCharsSpokenJa']=sum(row['spokenCharCount'] for row in s['steps'])
    assert sign['selectedCharacters']==2155
    sign['api'].update(calls=21,retries=10,probes=3,characters=5323,estimatedUsd=cost(5323),
        pronunciationRetake=dict(calls=7,characters=1498,estimatedUsd=cost(1498),probeCharacters=[x['characters'] for x in extra if x['name'].startswith('probe')]))
    return s,sign
def survey():
    backup()
    s,signed=source()
    save(WORK/'accepted.json',signed)
    measure.take=stem
    measure.QA=OUTQA
    measure.speech_input=lambda i,t,text: text if i==7 else text.replace(TAG,'ヴェるくしゃふと')
    measure.clip=lambda *args: None
    marks=load(QA/'reviewed.json')[:60]
    for i in PICKS:
        marks.extend(measure.survey(signed['selected'][i-1],s['steps']))
    save(OUTQA/'proposed.json',marks)
    print('source ts',[(x['text'],round(x['start']*1000)) for x in load(stem(8,4).with_suffix('.json'))[marks[72]['sourceCharStart']:marks[72]['sourceCharEnd']]])
def audition(name,clips,rate=24000):
    out=io.BytesIO()
    with wave.open(out,'wb') as w:
        w.setnchannels(1);w.setsampwidth(2);w.setframerate(rate)
        for j,clip in enumerate(clips):
            if j: w.writeframes(bytes(round(rate*.26)*2))
            w.writeframes(clip)
    (OUTQA/(name+'.b64')).write_bytes(base64.b64encode(out.getvalue()))
def clips(name,ch,regions):
    buf=source_pcm(stem(ch,PICKS[ch]).with_suffix('.f32'))
    chunks=[]
    for a,b in regions:
        v=buf[max(0,a*96):b*96]
        chunks.append(ff(*master.INPUT,'-i','pipe:0','-ac','1','-ar','24000','-f','s16le','-',feed=v.tobytes()))
    audition(name,chunks)
if __name__=='__main__' and sys.argv[1:]==['survey']:
    survey()
def finalize():
    s,sign=source()
    r=load(OUTQA/'proposed.json')
    r[68]['onsetMs']=5810
    r[72].update(onsetMs=22214,spanOnsetsMs=[22214,22762,23282,24376,24728,25460,25812],
        evidence=['voicing after silence','tap release','k burst','h breath','ch frication','ki onset','joined mo-o vowel, 20 ms listening brackets and formant transition before shi'])
    for i in PICKS:
        x=source_pcm(stem(i,PICKS[i]).with_suffix('.f32'))
        part=group(i,r)
        levels=measure.bins(x)
        for k,m in enumerate(part):
            end=(part[k+1]['onsetMs']//5 if k+1<len(part) else len(levels))
            while end*5>m['onsetMs']+75 and levels[end-1]<-45:end-=1
            m['endMs']=end*5
            m['audioNote']='Checked PCM attack and isolated audio for '+s['steps'][m['step']]['spokenJa'][:6]
            assert max(levels[m['onsetMs']//5:m['onsetMs']//5+18])>-36
    measure.reviewed(r)
    save(OUTQA/'reviewed.json',r)
    z=load(SYNC)
    assert z['steps'][:60]==load(V/SYNC.name)['steps'][:60]
    z.update(api=sign['api'],selectedCharacters=sign['selectedCharacters'],steps=[],chapters=[])
    frame=0
    extra=[load(f) for f in sorted(AUD.glob('request-*.json'))]
    for i,p in enumerate(sign['selected'],1):
        sub=group(i,s['steps'])
        pos=group(i,r)
        rows,pauses,end,tail=timing.schedule(sub,pos,p['samples'],frame,i==8)
        c=SRC['chapters'][i-1].copy()
        if i<=6:
            assert rows==group(i,SRC['steps']) and end==c['endFrame'] and c['tailSamples']==tail and pauses==[]
            assert sha(OUT/c['audioFile'])==c['audioSha256'] and load(OUT/c['characterFile'])['steps']==rows
        else:
            read=stem(i,p['take'])
            tokens=load(read.with_suffix('.json'))
            raw=source_pcm(read.with_suffix('.f32'))
            audio=timing.insert(array.array('f',raw),pauses,r)
            assert len(audio)//2==p['samples']+sum(t['addedSamples'] for t in pauses)
            if i==8:
                pt,=pauses
                k,l=2*pt['sourceSample'],2*pt['addedSamples']
                assert pt['afterStep']==72 and not any(audio[k:k+l]) and audio[:k]==raw[:k] and audio[k+l:]==raw[k:]
                assert r[72]['endMs']*48<k//2<r[73]['onsetMs']*48
            else:
                assert audio==raw and pauses==[]
            with (WORK/(c['id']+'.read.f32')).open('wb') as f:audio.tofile(f)
            c.update(startFrame=frame,endFrame=end,frameCount=end-frame,startSeconds=round(frame/FPS,6),
                     videoSeconds=round((end-frame)/FPS,6),sourceSeconds=p['seconds'],sourceSamples=p['samples'],
                     sourceSha256=p['mp3Sha256'],sourceApiChars=len(tokens),voiceSeconds=len(audio)/(2*HZ),
                     voiceOffsetSamples=frame*SPF+LEAD,leadSamples=LEAD,tailSamples=tail,audioSamples=(end-frame)*SPF,
                     tempo=1.0,selectedPass=p['take'],pauseEdits=pauses,apiChars=c['apiChars']+[
                         e['characters'] for e in extra if e['name'].startswith(c['id'])],
                     clampedEndpoints=sum(v<0 or v>p['seconds'] for t in tokens for v in (t['start'],t['end'])))
            for k in ('gainTrimDb','audioSha256','ebuLufsTruePeakLra','peakGuard','normalizationType','loudnormMeasurement'):c.pop(k)
            assert c['audioSamples']==LEAD+len(audio)//2+tail
            chars=timing.characters(rows,tokens,p['samples'],c['voiceOffsetSamples'],pauses)
            save(OUT/c['characterFile'],dict(chapter=c['chapter'],sourceSha256=c['sourceSha256'],sourceUnit='Seconds from original Lily take',
                timelineUnit='Milliseconds from film start',sourceSeconds=p['seconds'],timeScale=1.0,voiceOffsetSamples=c['voiceOffsetSamples'],
                pauseEdits=pauses,characters=chars,steps=rows))
            print(c['id'],p['seconds'],len(tokens),frame,end,tail,pauses,c['clampedEndpoints'],tokens[-1]['end'])
        z['steps'].extend(rows)
        z['chapters'].append(c)
        frame=end
    z.update(totalFrames=frame,durationSeconds=round(frame/FPS,6))
    z.pop('audio')
    print('total',frame,z['durationSeconds'],'motion',[(x['step'],x['motionRate']) for x in z['steps'] if x['motionRate']!=1])
    t=z['steps'][72]
    print(t)
    assert all(a['endFrame']==b['startFrame'] and a['speechEndMs']<=b['speechStartMs'] for a,b in zip(z['steps'],z['steps'][1:]))
    assert all(t['startFrame']*SPF+w['atMs']*48==on*48+z['chapters'][7]['voiceOffsetSamples'] for w,on in zip(t['voiceSync']['words'],t['sourceSpanOnsetsMs']))
    for module in (lock,subtitles,master,publish):
        module.MASTER=OUT
        module.STAGE=DECK
        module.SYNC=OUT/SYNC.name
        module.go_lock=lambda:sign
    save(OUT/SYNC.name,z)
    lock.D=B
    lock.script=lambda:s
    assert sha(D/'voiceover-script.md')==load(B/'narration-manifest.json')['voiceoverScript']['sha256']
    # lock.build checks the Markdown file in the deck, alongside original timing inputs.
    class Original:
        def __truediv__(self,f):
            return (D if f=='voiceover-script.md' else B)/f
    lock.D=Original()
    lock.stage()
    subtitles.build()
    for ext in ['srt','vtt']:
        for f in OUT.glob('*.'+ext):
            def captions(p):
                return [ln for ln in p.read_text().splitlines() if ' --> ' not in ln]
            assert captions(f)==captions(MASTER/f.name)
    print('All six caption payloads and companion preserved.')
if __name__=='__main__' and sys.argv[1:]==['finalize']:finalize()
def master_pair():
    import itertools
    z=load(OUT/SYNC.name)
    master.MASTER=OUT
    master.HERE=WORK
    assert z['chapters'][:6]==SRC['chapters'][:6]
    end6=z['chapters'][5]['endFrame']*SPF
    wav,aac,tmp=OUT/WAV,OUT/AAC,WORK/'joined.s24'
    with wave.open(str(MASTER/WAV),'rb') as w, tmp.open('wb') as f:
        assert w.getparams()[:3]==(2,3,HZ)
        for i in range(0,end6,HZ):
            f.write(w.readframes(min(HZ,end6-i)))
        assert f.tell()==end6*6
    n=z['totalFrames']*SPF
    gains=[master.normalize(c) for c in z['chapters'][6:]]
    trim=-0.05
    for _ in range(4):
        with tmp.open('r+b') as f:
            f.seek(end6*6)
            for c,g in zip(z['chapters'][6:],gains):
                master.write_chapter(c,round(g+trim,4),f)
        assert tmp.stat().st_size==n*6
        ff(*master.PCM,'-i',tmp,'-c:a','pcm_s24le',wav)
        ff('-i',wav,'-map','0:a:0','-c:a','aac','-aac_coder','fast','-profile:a','aac_low',
           '-b:a','192k','-ar','48000','-ac','2','-movie_timescale','48000','-metadata:s:a:0','language=jpn',aac)
        master.inspect(wav,n)
        bit_rate=master.inspect(aac,n,True)
        q,r=master.ebu(wav),master.ebu(aac)
        print('master',trim,'PCM',q,'AAC',r,'bps',bit_rate,flush=True)
        assert max(q[1],r[1])<=-2.3
        if q[0]==r[0]==-16:break
        trim+=round((-16-(q[0]+r[0])/2)*n/(n-end6),3)
    else: raise ValueError('Unbalanced master')
    for c in z['chapters'][6:]:
        p=OUT/c['audioFile']
        master.inspect(p,c['audioSamples'])
        c['ebuLufsTruePeakLra']=master.ebu(p)
        assert c['ebuLufsTruePeakLra'][1]<=-2.3
        c['audioSha256']=sha(p)
        print(c['id'],c['ebuLufsTruePeakLra'])
    z['audio']=SRC['audio'].copy()
    z['audio'].update(masterWavEbuLufsTruePeakLra=q,aacEbuLufsTruePeakLra=r,samples=n,measuredBitRate=bit_rate,
                      wavSha256=sha(wav),aacSha256=sha(aac),pcmSha256=sha(tmp))
    save(OUT/SYNC.name,z)
    print('master SHA',sha(OUT/SYNC.name))
    for name,lo,hi in [('join67',271,293.5),('join78',323.5,341),('dictation',343,361.5),('end',361.5,374.6)]:
        audition(name,[ff('-ss',str(lo),'-i',aac,'-t',str(hi-lo),'-ac','1','-ar','24000','-f','s16le','-')])
def validate():
    publish.go_lock=lambda:load(WORK/'accepted.json')
    publish.STAGE=DECK
    publish.MASTER=OUT
    publish.SYNC=OUT/SYNC.name
    z,hashes=publish.verify()
    assert all(sha(OUT/f)==sha(MASTER/f)==sha(V/f) for c in z['chapters'][:6] for f in (c['audioFile'],c['characterFile']))
    assert z['steps'][:60]==SRC['steps'][:60] and z['chapters'][:6]==SRC['chapters'][:6]
    m=load(DECK/'narration-manifest.json')
    script_new=load(DECK/'voiceover-script.json')
    assert script_new['steps'][:60]==script()['steps'][:60]
    for j,(r,o) in enumerate(zip(z['steps'],SRC['steps'])):
        assert all(r[k]==o[k] for k in ('ja','en','ko'))
        assert r['spokenJa']==script_new['steps'][j]['spokenJa']
        assert len(r['spokenJa'])==script_new['steps'][j]['spokenCharCount']
    def skeleton(doc,man):
        assert doc.count(mini(man))==1
        return HOLDS.sub(lambda x:x[1]+'-'+x[4],doc.replace(mini(man),'').replace(lock.SIX+mini(man['slots'][5]['settleMs']),lock.SIX).replace('return '+mini(man['steps'][72]['voiceSync'])+';',''))
    assert skeleton((D/'document.html').read_text(),load(D/'narration-manifest.json'))==skeleton((DECK/'document.html').read_text(),m)
    assert sha(COMPANION)==BASE['companionSha256']
    report=dict(frames=z['totalFrames'],duration=z['durationSeconds'],audio=z['audio'],api=z['api'],
                chapters=[c['frameCount'] for c in z['chapters']],step72=z['steps'][72],
                tracks=z['subtitleTracks'],files=hashes,deck={f:sha(DECK/f) for f in LOCKFILES},companionSha256=sha(COMPANION))
    save(WORK/'stage1-report.json',report)
    print('Verified all',len(hashes),'files. Identical display, chapter prefix, timing and companion checks passed.',hashes[SYNC.name])
if __name__=='__main__' and sys.argv[1:]==['master']:
    master_pair()
    validate()
