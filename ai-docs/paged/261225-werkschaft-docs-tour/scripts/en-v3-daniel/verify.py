from master import *
out=S/(name+'.mp4')
def packets(video,stream):
 return probe('-select_streams',stream,'-show_packets','-show_data_hash','sha256','-show_entries','packet=data_hash,pts,dts,duration,flags',video)['packets']
v,a=packets(out,'v'),packets(out,'a')
assert len(v)==z['totalFrames']==8996
assert sorted(p['pts'] for p in v)==list(range(0,len(v)*1000,1000))
assert all(p['dts']==(n-2)*1000 and p['duration']==1000 for n,p in enumerate(v))
assert all(p['pts']==p['dts']==(n-1)*1024 and p['duration']==1024 for n,p in enumerate(a))
assert packets('qa/first.mp4','v')==v
def sig(p):return [(o['pts'],o['dts'],o['data_hash']) for o in p]
assert sig(packets('qa/fast-first.mp4','a'))==sig(a)
print('Picture packets match reviewed frames. AAC matches listened packet bytes and timing.',len(v),len(a))
info=probe('-show_streams','-show_format',out)
vs,au,en,ko=info['streams']
save('qa/ffprobe.json',info)
assert vs['codec_name']=='h264' and vs['profile']=='High' and vs['pix_fmt']=='yuv420p' and vs['avg_frame_rate']==vs['r_frame_rate']=='30/1'
assert vs['height']==1080 and vs['width']==1920 and vs['field_order']=='progressive'
assert vs['color_space']==vs['color_primaries']==vs['color_transfer']=='bt709'
assert au['codec_name']=='aac' and au['profile']=='LC' and au['sample_rate']=='48000' and au['channels']==2
assert en['codec_name']==ko['codec_name']=='mov_text' and en['disposition']['default'] and not ko['disposition']['default']
assert [s['tags']['language'] for s in [au,en,ko]]==['eng','eng','kor']
assert float(vs['start_time'])==float(au['start_time'])==0
delta=round((float(au['duration'])-float(vs['duration']))*1000,3)
assert abs(delta)<25
with out.open('rb') as f:
 header=f.read(500000)
 assert 0<header.index(b'moov')<header.index(b'mdat')
 print('moov',header.index(b'moov'),'mdat',header.index(b'mdat'),'audio tail ms',delta)
allwords=[]
with wave.open(str(S/audio)) as master:
 assert (master.getnframes(),master.getnchannels(),master.getframerate(),master.getsampwidth())==(len(v)*1600,2,48000,3)
 for k,c in enumerate(z['chapters']):
  assert c['firstStep']==starts[k] and c['lastStep']==starts[k+1]-1
  assert 'K' in v[c['startFrame']]['flags'] and v[c['startFrame']]['pts']==1000*c['startFrame']
  assert c['startFrame']==z['steps'][starts[k]]['startFrame'] and c['endFrame']==z['steps'][starts[k+1]-1]['endFrame']
  assert c['startFrame']*1600+c['leadSamples']==c['voiceOffsetSamples']
  with wave.open(str(S/c['audioFile'])) as w:
   assert w.getnframes()==c['frameCount']*1600
   vbuf=w.readframes(w.getnframes())
   assert vbuf==master.readframes(w.getnframes())
   assert not any(vbuf[:6*c['leadSamples']]) and not any(vbuf[-6*c['tailSamples']:])
  checks=load(f'qa/capture-{k}.json')
  assert checks['sha']==z['documentSha256']==sha(OUT/'document.html') and checks['frames']==c['frameCount'] and not checks['errors']
  data=load(S/c['wordFile'])
  assert data['timeScale']==c['tempo']==1 and len(data['words'])==c['wordCount']
  words=data['words']
  assert words[-1]['endMs']==round((c['voiceOffsetSamples']/48000+c['voiceSeconds'])*1000)
  assert words[0]['startMs']>=c['startFrame']/30*1000
  for w in words:
   a0=w.get('measuredOnsetMs',round(w['sourceStart']*1000))
   shift=sum(e['addedSamples'] for e in c.get('pauseEdits',[]) if e['sourceSeconds']<w['sourceStart'])
   assert w['startMs']==round((c['voiceOffsetSamples']+shift)/48+a0)
  allwords.extend(words)
assert len(allwords)==675 and all(x['startMs']<x['endMs'] for x in allwords)
assert all(x['endMs']<=y['startMs'] for x,y in zip(allwords,allwords[1:]))
print('WAVs sum to',len(v)*1600,'stereo samples. 675 word starts consistent')
frame=0;changes=[]
for j,row in enumerate(z['steps']):
 assert frame==row['startFrame'] and row['step']==j
 frame+=row['frameCount']
 assert frame==row['endFrame'] and row['motionRate']>=1
 assert (row['frameCount']-1)*1000/30*row['motionRate']>row['visualSettleMs']==src[j]['settleMs']==man['motion']['settleMs'][j]
 assert row['en']==src[j]['en'] and row['ko']==src[j]['ko']
 ww=[x for x in allwords if x['step']==j]
 assert row['en']==' '.join(x['text'] for x in ww)
 assert row['speechStartMs']==ww[0]['startMs'] and row['speechEndMs']==ww[-1]['endMs']
 assert row['startFrame']/30*1000<=row['speechStartMs']
 check=load(f'qa/step-{j}.json')
 assert check['step']==j and check['frames']==row['frameCount'] and check['changes']>1
 changes.append(check['changes'])
assert frame==len(v)
print('76 steps, motion on all. Total distinct consecutive picture runs',sum(changes),'minimum',min(changes))
dictated=[w for w in allwords if w['step']==72]
row=z['steps'][72]
states=load('qa/dictation.json')
assert row['motionRate']==src[72]['motionRate']==man['steps'][72]['motionRate']==1
assert row['voiceSync']==man['steps'][72]['voiceSync']==src[72]['voiceSync']
assert states[-1]['reply']==1 and states[-1]['frame']==row['frameCount']-1
assert len(states)==15 and len(dictated)==len(row['voiceSync']['words'])==13
for w,vw,diag in zip(dictated,row['voiceSync']['words'],states[1:-1]):
 assert norm(vw['text'])==norm(w['text'])
 assert vw['atMs']==round(w['startMs']-row['startFrame']*1000/30)
 assert 0<diag['ms']-vw['atMs']<=1000/30+.001
assert int(vw['atMs'])+680==row['refineMs']==row['sendMs']-440==row['replyMs']-700
assert row['videoHoldMs']-row['replyMs']>=1000
def ms(t):
 hh,mm,sec,frac=map(int,re.split(r'[:,.]',t))
 return ((hh*60+mm)*60+sec)*1000+frac
for i,lang in enumerate(['en','ko']):
 frommp4=ff('-i',out,'-map',f'0:s:{i}','-f','srt','-').decode().replace('\r','').strip()
 p=S/f'werkschaft-tour-en-{lang}'
 sr=p.with_suffix('.srt').read_text().strip()
 assert sr==frommp4
 cues=sr.split('\n\n');vtt=p.with_suffix('.vtt').read_text().strip().split('\n\n')
 assert vtt.pop(0)=='WEBVTT' and len(cues)==len(vtt)==z['subtitleTracks'][i]['cues']
 assert ' '.join(' '.join(c.splitlines()[2:]) for c in cues)==' '.join(s[lang] for s in src)
 n=0;prev=0
 for j,(cs,cv) in enumerate(zip(cues,vtt)):
  lines=cs.splitlines()
  assert lines[1].replace(',','.')+'\n'+'\n'.join(lines[2:])==cv
  assert 1<=len(lines)-2<=2 and max(map(len,lines[2:]))<=42
  a0,b0=map(ms,lines[1].split(' --> '))
  assert prev<=a0<b0;prev=b0
  if lang=='ko':
   st=z['steps'][j]
   assert (a0,b0,' '.join(lines[2:]))==(st['speechStartMs'],st['speechEndMs'],st['ko'])
  else:
   nn=n+len(' '.join(lines[2:]).split())
   assert (a0,b0)==(allwords[n]['startMs'],allwords[nn-1]['endMs'])
   n=nn
 assert n==675 or len(cues)==76
 print(lang,len(cues),'mov_text SRT WebVTT text and timings match')
p=probe('-show_streams',S/'werkschaft-tour-en-v3-poster.jpg')['streams'][0]
assert (p['width'],p['height'])==(1920,1080)
assert sha(S/'poster-en-v3.jpg')==sha(S/'werkschaft-tour-en-v3-poster.jpg')
for t in [S/audio,out]:
 r=ebu(t)
 assert r[0]==-16 and r[1]<=-2.3
 print(t.name,'R128',r)
assert r==z['audio']['aacEbuLufsTruePeakLra']
ff('-xerror','-threads','4','-i',out,'-map','0:v','-map','0:a','-f','null','-')
print('All audio and video decoded without errors')
z['video']=dict(width=1920,height=1080,pixelFormat='yuv420p',codec='H.264 High',crf=18,preset='medium',color='BT.709',faststart=True,bitRate=int(vs['bit_rate']),motionSteps=len(changes))
z['audio'].update(bitRate=int(au['bit_rate']),mp4DurationSeconds=float(au['duration']),durationDeltaMs=delta)
z['captionTiming']='English cues use first and last word boundaries. Korean cues use the corresponding step speech intervals. Source times are raw provider seconds. Timeline times reflect decoded end clamps, measured onset corrections, and silent padding.'
z['steps'][72]['wordAppearanceFrames']=[d['global'] for d in states[1:-1]]
save(S/'sync-manifest.json',z)
save('qa/verified.json',dict(hash=sha(out),delta=delta,videoPackets=len(v),audioPackets=len(a),audioR128=r))
