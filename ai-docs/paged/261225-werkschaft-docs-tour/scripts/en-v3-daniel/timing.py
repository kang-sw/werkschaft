from base import *
import array
# Actual word attacks measured against decoded audio, with the unedited
# provider records carried separately. Ignore the duration of directing tags.
opening=[37,47,39,42,53,67,49,72]
dictated=load('onsets.json')
dictated[0]=17092
frame=0;chapters=[];steps=[]
for i,(lo,hi,take) in enumerate(zip(starts,starts[1:],load('takes.json')),1):
 section=src[lo:hi]; ch=section[0]['chapter']; fn=stem(i,take)
 tokens=load(R/(fn+'.plan.json'))['tokens']
 provider=load(R/(fn+'.json'))['words']
 w=[x for x in provider if norm(x['text']) and not x['text'].startswith('[')]
 pcm=Path(f'dry{i}.raw').read_bytes()
 secs=len(pcm)/384000
 assert len(pcm)%8==0
 lead=5
 origin=frame;offset=(origin+lead)*1600
 pauses=[]
 if i==8:
  p=21200*48
  gap=1200*48
  f=array.array('f',pcm)
  peak=max(map(abs,f[p*2-960:p*2+960]))
  assert peak<0.0001
  f[p*2:p*2]=array.array('f',[0.])*(gap*2)
  pcm=f.tobytes()
  pauses=[dict(sourceSeconds=21.2,addedSamples=gap,peakDbfs=round(20*math.log10(peak),2))]
 Path(f'read{i}.raw').write_bytes(pcm)
 # Reserve about 0.61s between reads, including the next chapter's five-frame visual lead.
 count=lead+round((len(pcm)/384000+(1.27 if i==8 else .445))*30)
 tail=count*1600-lead*1600-len(pcm)//8
 last=origin+count
 words=[];rows=[];idx=0;vi=0
 for n,t in enumerate(tokens):
  j=t['step'];a=idx;target=norm(t['spoken']);got=''
  while got!=target:
   assert idx<len(w) and target.startswith(got),(j,t,got)
   got+=norm(w[idx]['text']);idx+=1
  aa=w[a]['start'];bb=w[idx-1]['end']
  onset=round(aa*1000)
  end=min(round(bb*1000),round(secs*1000))
  if n==0:onset=opening[i-1]
  if i==3 and t['text']=='Both':onset=14025
  if i==4 and t['text']=='Simple':onset=5865
  if j==72:
   onset=dictated[vi]
   end=[17328,17700,18094,18320,18809,19162,19415,19536,19680,19952,20062,20248,20780][vi]
   vi+=1
  if j==73 and t['text']=='Compaction,':onset=21682
  if j==74 and t['text']=='You':onset=27223
  shift=1200 if j>72 else 0
  word=dict(step=j,text=t['text'],spoken=' '.join(x['text'] for x in w[a:idx]),sourceStart=aa,sourceEnd=bb,startMs=round(offset/48+onset+shift),endMs=round(offset/48+end+shift))
  if round(aa*1000)!=onset or j==72:word['measuredOnsetMs']=onset
  words.append(word)
 assert idx==len(w) and len(words)==sum(x['wordCount'] for x in section)
 assert all(x['startMs']<x['endMs'] for x in words)
 assert all(a['endMs']<=b['startMs'] for a,b in zip(words,words[1:]))
 for s in section:
  j=s['step'];g=[t for t in words if t['step']==j]
  assert ' '.join(x['text'] for x in g)==s['en']
  rows.append(dict(step=j,chapter=ch,localStep=s['localStep'],nominalHoldMs=s['defaultHoldMs'],visualSettleMs=s['settleMs'],speechStartMs=g[0]['startMs'],speechEndMs=g[-1]['endMs'],en=s['en'],ko=s['ko']))
 frames=[origin]+[round((r['speechStartMs']-{33:360,65:260,75:280}.get(r['step'],180))*30/1000) for r in rows[1:]]+[last]
 for r,u,v in zip(rows,frames,frames[1:]):
  j=r['step'];fc=v-u
  assert fc>=11 and u*1000/30<=r['speechStartMs']
  if j==72:
   assert vi==13
   vs=dict(prefix=src[72]['voiceSync']['prefix'],words=[dict(text=w['text'],atMs=round(o+offset/48-u*1000/30)) for w,o in zip(src[72]['voiceSync']['words'],dictated)])
   ref=vs['words'][-1]['atMs']+680;snd=ref+440;rep=snd+260
   settle=rep+800
   r.update(voiceSync=vs,visualSettleMs=settle,refineMs=ref,sendMs=snd,replyMs=rep)
   assert all(round(x['startMs']-u*1000/30)==a['atMs'] for x,a in zip([x for x in words if x['step']==72],vs['words']))
  rate=round(max(1,(r['visualSettleMs']+(50 if i==1 else 180))*30/1000/(fc-1)),6)
  assert (fc-1)*1000/30*rate>r['visualSettleMs'] and (j!=72 or rate==1)
  r.update(startFrame=u,endFrame=v,frameCount=fc,videoHoldMs=round(fc*1000/30,3),motionRate=rate)
  print(j,u,fc,r['speechStartMs'],r['speechEndMs'],rate)
  steps.append(r)
 calls=[int(p.read_text()) for p in sorted(R.glob(cname(i)+'-t*.sent'))]
 c=dict(id=cname(i),chapter=ch,firstStep=lo,lastStep=hi-1,startFrame=origin,endFrame=last,frameCount=count,startSeconds=round(origin/30,6),videoSeconds=round(count/30,6),nominalMs=sum(r['defaultHoldMs'] for r in section),sourceSeconds=secs,voiceSeconds=len(pcm)/384000,voiceOffsetSamples=offset,leadSamples=lead*1600,tailSamples=tail,audioSamples=count*1600,wordCount=len(words),voiceWpm=round(len(words)*60/(len(pcm)/384000),2),tempo=1.0,selectedPass=take,apiChars=calls,wordFile='chapters/'+cname(i)+'.json',audioFile='chapters/'+cname(i)+'.wav')
 if pauses:c['pauseEdits']=pauses
 chapters.append(c)
 save(S/c['wordFile'],dict(chapter=ch,sourceUnit='seconds from original Daniel take',timelineUnit='milliseconds from video start',timeScale=1.0,words=words,sourceWords=w,pauseEdits=pauses))
 frame=last
calls=[v for c in chapters for v in c['apiChars']]
api=dict(provider='OpenRouter',model='elevenlabs/eleven-v4',voice='daniel',calls=len(calls),retries=len(calls)-8,characters=sum(calls),usdPerThousandCharacters=.08,estimatedUsd=round(sum(calls)*.08/1000,6))
z=dict(revision='3-daniel',sourceRevision='3.0',documentSha256=sha(OUT/'document.html'),fps=30,totalFrames=frame,durationSeconds=round(frame/30,6),nominalMs=sum(c['nominalMs'] for c in chapters),words=sum(c['wordCount'] for c in chapters),wpm=round(675*1800/frame,2),audioRate=48000,samplesPerFrame=1600,api=api,chapters=chapters,steps=steps)
assert z['words']==675 and z['nominalMs']==263250 and len(steps)==76
save(S/'sync-manifest.json',z)
print(z['totalFrames'],z['durationSeconds'],api,steps[72])
for c in chapters:print(c['id'],c['selectedPass'],c['sourceSeconds'],c['voiceSeconds'],c['wordCount'],c['videoSeconds'])
