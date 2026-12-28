"""Sample-indexed alignment, with an optional silent extension after Step 72."""
from base import *
from wavecheck import positions,span_offsets,source
import array

def cutsample(j):
    return {33:360,65:260,75:280}.get(j,180)*48

def markers(i,origin,n,marks):
    indexes=positions(i)
    offsets={j:marks['steps'][str(j)]*48 for j in indexes}
    assert all(isinstance(v,int) and 0<=v<n for v in offsets.values())
    assert list(offsets.values())==sorted(set(offsets.values()))
    lead=5*SPF
    base=origin*SPF+lead
    cuts={j:(origin if j==STARTS[i-1] else round((base+t-cutsample(j))/SPF)) for j,t in offsets.items()}
    gap=0;voice=None;splice=None
    if i==8:
        measured=marks['spans']
        assert len(measured)==9 and measured==sorted(set(measured))
        assert measured[0]*48==offsets[72] and measured[-1]*48<offsets[73]
        words=[];visible=[]
        for span,ms in zip(SPANS,measured):
            true=base+ms*48
            first=true//SPF+1
            rel=round((true-cuts[72]*SPF)/48)
            if cuts[72]+rel*48//SPF+1!=first:
                rel=math.floor((true-cuts[72]*SPF)/48)
            assert 0<first*SPF-true<=SPF and cuts[72]+rel*48//SPF+1==first
            words.append(dict(text=span,atMs=rel))
            visible.append(first)
        ref=words[-1]['atMs']+680
        snd=ref+440
        rep=snd+260
        settle=rep+800
        voice=dict(voiceSync=dict(prefix=src[72]['voiceSync']['prefix'],words=words),
                   visualSettleMs=settle,refineMs=ref,sendMs=snd,replyMs=rep,
                   wordAppearanceFrames=visible,measuredSourceOnsetsMs=measured)
        # Retain 400 ms even at the timestamp of the last rendered frame.
        extra=max(0,cuts[72]+math.ceil((settle+400)*48/SPF)+1-cuts[73])
        gap=extra*SPF
        if extra:
            assert isinstance(marks['pauseAtMs'],int)
            splice=marks['pauseAtMs']*48
            assert measured[-1]*48+480<splice<offsets[73]-480
            for j in range(73,76):
                cuts[j]+=extra
    duration=n+gap
    count=5+round((duration+(1270 if i==8 else 445)*48)/SPF)
    if i==8:
        # An integer number of 1024-sample AAC packets, including the final silent tail.
        count+=(-(origin+count))%16
    end=origin+count
    cuts[STARTS[i]]=end
    return offsets,base,cuts,voice,splice,gap,end

def extend(pcm,splice,gap):
    if not gap:
        return pcm,[]
    f=array.array('f',pcm[(splice-480)*8:(splice+480)*8])
    peak=max(map(abs,f))
    assert len(f)==1920 and peak<.0001,('splice must be silent',db(peak))
    data=pcm[:splice*8]+bytes(gap*8)+pcm[splice*8:]
    assert data[:splice*8]+data[(splice+gap)*8:]==pcm
    return data,[dict(sourceSeconds=splice/HZ,sourceSample=splice,addedSamples=gap,
                      peakDbfs=db(peak),reason='Step 72 reply and settled hold')]

def schedule(i,origin,n,chars,marks):
    verify_chars(i,chars)
    indexes=positions(i)
    offsets,base,cuts,voice,splice,gap,end=markers(i,origin,n,marks)
    rows=[];words=[]
    for j,p in indexes.items():
        s=src[j]
        u,v=cuts[j],cuts[j+1]
        shift=gap if j>72 else 0
        stop=offsets.get(j+1,n)
        if j==72 and gap:
            stop=splice
        q=p+len(s['tts'])
        # Retain the exact source timestamps separately. The displayed bounds
        # use measured attacks and cannot reach outside their decoded interval.
        anchors={0:offsets[j]}
        if s['tts'][0]=='“':
            anchors[1]=offsets[j]
        if j==72:
            anchors.update({k:ms*48 for k,ms in zip(span_offsets(),marks['spans'])})
        for text,ms in marks.get('phraseStarts',{}).get(str(j),{}).items():
            anchors[s['tts'].index(text)]=ms*48
        anchors[q-p]=stop
        points=sorted(anchors)
        starts=[]
        for a,b in zip(points,points[1:]):
            left,right=anchors[a],anchors[b]
            assert left<=right
            starts.append(left)
            for k in range(a+1,b):
                starts.append(max(left,min(right,round(chars[p+k]['start']*HZ))))
        starts.append(stop)
        assert len(starts)==q-p+1 and starts==sorted(starts)
        def absms(z):
            return round((base+shift+z)/48)
        part=[]
        for k,x in enumerate(chars[p:q]):
            a,b=starts[k:k+2]
            word=dict(step=j,text=x['text'],sourceStart=x['start'],sourceEnd=x['end'],
                      startMs=absms(a),endMs=absms(b))
            if k in anchors:
                word['measuredOnsetMs']=a/48
            if x['end']*HZ>n:
                word['clampedToSourceEnd']=True
            if word['startMs']==word['endMs']:
                assert not word['text'].isalnum(),word
                word['instantPunctuation']=True
            part.append(word)
        words.extend(part)
        cue_end=stop
        if str(j) in marks.get('ends',{}):
            cue_end=marks['ends'][str(j)]*48
            assert offsets[j]<cue_end<=stop
        fc=v-u
        assert fc>=2 and u*SPF<=base+shift+offsets[j]
        row=dict(step=j,id=s['id'],chapter=s['chapter'],localStep=s['localStep'],nominalHoldMs=s['defaultHoldMs'],
                 visualSettleMs=s['settleMs'],speechStartMs=absms(offsets[j]),speechEndMs=absms(cue_end),
                 startFrame=u,endFrame=v,frameCount=fc,videoHoldMs=round(fc*1000/FPS,3),
                 sourceStartMs=round(chars[p]['start']*1000,3),sourceOnsetMs=offsets[j]/48,
                 zh=s['zh'],en=s['en'],ko=s['ko'])
        if j==72:
            row.update(voice)
            assert (fc-1)*SPF>=48*(row['visualSettleMs']+400)
            assert [part[k]['startMs'] for k in span_offsets()]==[absms(ms*48) for ms in marks['spans']]
        rate=round(max(1.,(row['visualSettleMs']+(50 if i==1 else 180))*48/((fc-1)*SPF)),6)
        assert (fc-1)*SPF*rate>row['visualSettleMs']*48 and (j!=72 or rate==1.)
        assert row['speechStartMs']<row['speechEndMs']
        row['motionRate']=rate
        rows.append(row)
    assert all(a['endMs']<=b['startMs'] for a,b in zip(words,words[1:]))
    assert all(w['startMs']<=w['endMs']<=round((base+n+gap)/48) for w in words)
    return rows,words,base,splice,gap,end

def build():
    require_lock()
    original()
    review=read(API_CLOSED)
    assert review['api']==costs()
    marks=read(QA/'onsets.json')
    assert marks['reviewed'] is True and all(marks['spanNotes']) and len(marks['spanNotes'])==9
    assert set(marks['steps'])==set(map(str,range(76)))
    frame=0;chapters=[];steps=[]
    for i,q in enumerate(review['selected'],1):
        t,pcm,chars=source(i)
        n=len(pcm)//8
        rows,words,base,splice,gap,end=schedule(i,frame,n,chars,marks)
        data,pauses=extend(pcm,splice,gap)
        (RAW/(tag(i)+'-read.raw')).write_bytes(data)
        chapter=rows[0]['chapter']
        count=end-frame
        c=dict(id=tag(i),chapter=chapter,firstStep=rows[0]['step'],lastStep=rows[-1]['step'],
               startFrame=frame,endFrame=end,frameCount=count,startSeconds=round(frame/FPS,6),
               videoSeconds=round(count/FPS,6),nominalMs=sum(x['nominalHoldMs'] for x in rows),
               sourceSeconds=n/HZ,voiceSeconds=(n+gap)/HZ,voiceOffsetSamples=base,
               leadSamples=base-frame*SPF,tailSamples=end*SPF-base-n-gap,audioSamples=count*SPF,
               characters=len(chars),tempo=1.0,selectedPass=parse(t)[1],selectedTake=t,pauseEdits=pauses,
               apiChars=[v for k,v in review['api']['attempts'].items() if parse(k)[0]==i],
               sourceSha256=q['mp3Sha256'],timestampSha256=q['timestampSha256'],sourcePcmSha256=q['pcmSha256'],
               providerEndOverrunMs=q['providerEndOverrunMs'],listening=q['listening'],
               wordFile='chapters/'+tag(i)+'.json',audioFile='chapters/'+tag(i)+'.wav')
        assert c['leadSamples']+c['tailSamples']+len(data)//8==c['audioSamples']
        save(MASTER/c['wordFile'],dict(chapter=chapter,sourceUnit='seconds from original Lily take',
            timelineUnit='milliseconds from start, clamped to decoded audio',timeScale=1.0,
            words=words,sourceCharacters=chars,pauseEdits=pauses))
        chapters.append(c)
        steps.extend(rows)
        print(t,n/HZ,frame,end,count,'gap',gap,'ms drift',[round(x['sourceOnsetMs']-x['sourceStartMs']) for x in rows])
        frame=end
    assert len(steps)==76 and len(chapters)==8 and frame*SPF%1024==0
    assert all(a['endFrame']==b['startFrame'] and a['speechEndMs']<=b['speechStartMs'] for a,b in zip(steps,steps[1:]))
    z=dict(revision='zh-Hans-v3-lily',sourceRevision='3.0',stage='Stage 1 audio and captions',language='zh-Hans',
           preTtsSha256=DOC,documentSha256=DOC,englishSyncSha256=EN_HASH,fps=FPS,totalFrames=frame,
           durationSeconds=round(frame/FPS,6),nominalMs=man['totalMs'],audioRate=HZ,samplesPerFrame=SPF,
           characters=sum(c['characters'] for c in chapters),api=review['api'],chapters=chapters,steps=steps)
    z['alignment']=dict(source='Provider character records in seconds, limited to each decoded PCM extent. Unvoiced punctuation at boundaries may be instantaneous.',measured='All 76 step attacks and 24 intra-step subtitle boundaries checked against 48 kHz PCM.',voiceSync='Step 72 onsets are measured from the first frame of the step. Each phrase displays on the first frame strictly after its onset.',voiceSyncEvidence=marks['spanNotes'])
    save(MASTER/SYNC,z)
    print(frame,z['durationSeconds'],steps[72])

if __name__=='__main__':
    build()
