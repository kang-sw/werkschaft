"""Run the timeline, stream, playback, voice and subtitle gates on the final movie."""
from stage2 import *
import struct

pins()
capture_proofs()
validate_master(z)
movie=sha(MP4)
for artifact in ['colors','spectral','picture-frames']:
    assert read(Q/(artifact+'.json'))['videoSha']==movie
info=inspect('-show_streams','-show_format',MP4)
save(Q/'ffprobe.json',info)
v,a,*subs=info['streams']
assert (v['codec_name'],v['profile'],v['width'],v['height'],v['pix_fmt'],v['field_order'])==('h264','High',1920,1080,'yuv420p','progressive')
assert v['r_frame_rate']==v['avg_frame_rate']=='30/1'
assert v['time_base']=='1/30000' and int(v['duration_ts'])==9648000
assert v['color_space']==v['color_transfer']==v['color_primaries']=='bt709' and v['color_range']=='tv'
assert (a['codec_name'],a['profile'],a['time_base'],a['channels'],a['sample_rate'])==('aac','LC','1/48000',2,'48000')
assert a['tags']['language']=='zho' and int(a['duration_ts'])==15436800
assert int(a['start_pts'])==int(v['start_pts'])==0
assert float(a['duration'])==float(v['duration'])==float(info['format']['duration'])==321.6
pack_v,pack_a=packets(MP4,'v:0'),packets(MP4,'a:0')
assert len(pack_v)==9648 and len(pack_a)==15076
assert sorted(p['pts'] for p in pack_v)==list(range(0,9648000,1000))
assert all(p['dts']==(n-2)*1000 and p['duration']==1000 for n,p in enumerate(pack_v))
assert all(p['pts']==p['dts']==(n-1)*1024 and p['duration']==1024 for n,p in enumerate(pack_a))
assert pack_a==packets(V/AAC,'a:0')
assert picture_hash('-i',MP4)==read(Q/'colors.json')['picture']
atoms={}
with MP4.open('rb') as f:
    length=MP4.stat().st_size
    while f.tell()<length:
        pos=f.tell()
        size,kind=struct.unpack('>I4s',f.read(8))
        if size==1:
            size=struct.unpack('>Q',f.read(8))[0]
        if size==0:
            size=length-pos
        assert size>=8 and pos+size<=length
        atoms.setdefault(kind,pos)
        f.seek(pos+size)
assert atoms[b'moov']<atoms[b'mdat']
print('Video and audio presentation span exactly 321.600 s. Fast start confirmed.')
chars=[]
for k,c in enumerate(z['chapters']):
    start=c['startFrame']
    assert 'K' in pack_v[start]['flags'] and pack_v[start]['pts']==1000*start
    assert (c['firstStep'],c['lastStep'])==(STARTS[k],STARTS[k+1]-1)
    assert (start,c['endFrame'])==(z['steps'][c['firstStep']]['startFrame'],z['steps'][c['lastStep']]['endFrame'])
    assert start*SPF+c['leadSamples']==c['voiceOffsetSamples']
    ww=read(V/c['wordFile'])['words']
    assert len(ww)==c['characters']
    chars.extend(ww)
assert len(chars)==1521
assert all(w['startMs']<=w['endMs'] for w in chars)
assert all(x['endMs']<=y['startMs'] for x,y in zip(chars,chars[1:]))
total=0
changes=[]
for j,r in enumerate(z['steps']):
    assert j==r['step'] and r['startFrame']==total
    total+=r['frameCount']
    assert total==r['endFrame']
    assert r['motionRate']>=1 and (r['frameCount']-1)*1000/30*r['motionRate']>r['visualSettleMs']
    assert r['startFrame']*SPF<=r['speechStartMs']*48+24
    ww=[w for w in chars if w['step']==j]
    assert ''.join(w['text'] for w in ww)==src[j]['tts']
    assert r['speechStartMs']==ww[0]['startMs']
    # The spoken end of step 72 precedes the provider's closing quote.
    if j==72:
        assert r['speechEndMs']==303880<=ww[-1]['endMs']
    else:
        assert r['speechEndMs']==ww[-1]['endMs']
    data=read(Q/f'step-{j}.json')
    assert (data['step'],data['frames'],data['motionRate'])==(j,r['frameCount'],r['motionRate'])
    assert data['changes']>1
    changes.append(data['changes'])
assert total==9648
r=z['steps'][72]
states=read(Q/'dictation.json')
assert [s['count'] for s in states]==[0,1,2,3,4,5,6,7,8,9,9]
assert states[0]['global']==8997 and states[-1]['global']==9175 and states[-1]['reply']==1 and states[-1]['lines']==2
assert [s['global'] for s in states[1:-1]]==r['wordAppearanceFrames']
for i,(w,s) in enumerate(zip(r['voiceSync']['words'],states[1:-1],strict=True)):
    assert s['spans']==SPANS[:i+1] and w['text']==SPANS[i]
    assert s['global']==8997+s['frame']
    assert 0<s['frame']*SPF-w['atMs']*48<=SPF
    assert 0<s['global']*SPF-(z['chapters'][7]['voiceOffsetSamples']+r['measuredSourceOnsetsMs'][i]*48)<=SPF
assert r['refineMs']==w['atMs']+680==r['sendMs']-440==r['replyMs']-700
assert (r['frameCount']-1)*SPF>=(r['visualSettleMs']+400)*48
print('76 steps with motion. Nine dictation span onsets and settled reply verified.')
check_captions(z,V,D/'en-v3-subtitles')
for i,(sub,t,track) in enumerate(zip(subs,z['subtitleTracks'],TRACKS,strict=True)):
    code,locale,label,count=track
    assert sub['codec_name']=='mov_text' and sub['tags']['language']==code
    assert sub['tags']['handler_name']==label and sub['disposition']['default']==int(i==0)
    extracted=ff('-i',MP4,'-map',f'0:s:{i}','-f','srt','-').decode().replace('\r','').strip()
    assert extracted==load(V/t['srt']).strip(),locale
    assert len(extracted.split('\n\n'))==count
    print(locale,count,'matching MP4, SRT and WebVTT cues')
assert sha(S/POSTERS[0])==sha(S/POSTERS[1])
p=probe(S/POSTERS[0])[0]
assert (p['width'],p['height'],p['codec_name'])==(1920,1080,'mjpeg')
loudness=ebu(MP4)
assert loudness==z['audio']['aacEbuLufsTruePeakLra'] and loudness[0]==-16 and loudness[1]<=-2.3
ff('-threads','2','-i',MP4,'-map','0:v:0','-map','0:a:0','-f','null','-')
assert sha(MP4)==movie
z['stage']='Stage 2 final video, audio and captions'
z['video']=dict(file=NAME,width=1920,height=1080,fps=FPS,pixelFormat='yuv420p',codec='H.264 High',
                crf=18,preset='medium',color='BT.709',range='tv',faststart=True,workers=2,encoderThreads=2,
                bitRate=int(v['bit_rate']),motionSteps=len(changes),posterFrame=POSTER_FRAME,posters=POSTERS)
z['audio'].update(bitRate=int(a['bit_rate']),mp4DurationSeconds=float(a['duration']),durationDeltaMs=0)
z['alignment']['verification']=z['alignment']['verification'].split(' Appearance frames')[0]+' Captured all 179 frames of step 72 with live state checks. All nine appearances matched their scheduled frames within one frame of the measured attacks.'
z['artifactHashes'].update({f:sha(S/f) for f in [NAME,*POSTERS]})
save(S/SYNC,z)
save(Q/'verified.json',dict(hash=movie,manifest=sha(S/SYNC),videoPackets=len(pack_v),audioPackets=len(pack_a),
                            audioR128=loudness,minimumChanges=min(changes),totalChanges=sum(changes)))
print('Full decode passed',movie,'R128',loudness)
