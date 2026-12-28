"""Audio-only, native-speed PCM mastering and AAC delivery."""
from base import *
import wave
from decode import listen

COMP='acompressor=threshold=0.09:ratio=1.6:attack=2:release=75:detection=rms'
NORM='loudnorm=I=-16:TP=-2.8:LRA=11:print_format=json'
READ=['-f','f32le','-ar','48000','-ac','2']
WORK=D/'processing'

def execute(*args):
    p=sp.run(['ffmpeg','-threads','1','-filter_threads','1','-nostats','-nostdin','-hide_banner','-xerror','-y',*args],capture_output=True)
    log=p.stderr.decode()
    if p.returncode:
        raise RuntimeError(log[-1500:])
    return log
def ebu(p):
    s=execute('-i',p,'-map','0:a:0','-af','ebur128=peak=true:framelog=verbose','-f','null','-').split('Summary:')[-1]
    return [float(re.search(k+r':\s+(-?\d+\.\d+)',s)[1]) for k in ('I','Peak','LRA')]
def measure(s):
    return json.loads(s[s.rindex('{'):s.rindex('}')+1])
def pcm_count(p):
    with wave.open(str(p),'rb') as f:
        assert (f.getframerate(),f.getnchannels(),f.getsampwidth())==(48000,2,3)
        return f.getnframes()
def normalize(raw,tmp,headroom=3.15):
    args=READ+['-i',raw,'-af']
    data=measure(execute(*args,COMP+','+NORM,'-f','null','-'))
    level=float(data['input_i'])
    for margin in (headroom,headroom+.45,headroom+1.0):
        limit=min(.999,10**((level+16-margin)/20))
        guard=f'aresample=192000,alimiter=level=0:limit={limit:.8f}:attack=3:release=45:latency=1,aresample=48000'
        chain=','.join((COMP,guard,NORM))
        m=measure(execute(*args,chain,'-f','null','-'))
        if float(m['input_tp'])-float(m['input_i'])-16>-2.82:
            continue
        second=chain+':linear=true:measured_I={input_i}:measured_LRA={input_lra}:measured_tp={input_tp}:measured_thresh={input_thresh}:offset={target_offset},aresample=48000'.format(**m)
        passed=measure(execute(*args,second,'-ar','48000','-ac','2','-c:a','pcm_s24le',tmp))
        if passed['normalization_type']=='linear':
            assert raw.stat().st_size==pcm_count(tmp)*8
            measured=ebu(tmp)
            return dict(peakGuard=guard,normalization='linear',guardedInputLUFS=float(m['input_i']),
                        guardedInputTP=float(m['input_tp']),normalizedEbu=measured)
    raise RuntimeError('Insufficient headroom for linear normalization')

def normalized(stem,margin):
    require_lock()
    WORK.mkdir(exist_ok=True)
    trace=WORK/(stem+'-norm.json')
    raw=RAW/(stem+'-read.raw')
    wav=WORK/(stem+'.wav')
    key=[sha(raw),margin,COMP,NORM]
    if trace.exists() and wav.exists():
        a=read(trace)
        if a['key']==key and sha(wav)==a['sha256']:
            return a['result']
    r=normalize(raw,wav,margin)
    save(trace,dict(key=key,sha256=sha(wav),result=r))
    return r

def chapter_audio(c,src,out,trim):
    measured=c['normalizedEbu']
    # The padded chapters have a different EBU gate from the unpadded originals.
    correction={'ch05':-.1,'ch06':.1}.get(c['id'],0.)
    gain=round(min(-16-measured[0],-2.75-measured[1])+trim+correction,4)
    assert c['audioSamples']==c['frameCount']*SPF==pcm_count(src)+c['leadSamples']+c['tailSamples']
    filters=f"volume={gain}dB,adelay={c['leadSamples']}S:all=1,apad=whole_len={c['audioSamples']}"
    ff('-i',src,'-af',filters,'-ar','48000','-ac','2','-c:a','pcm_s24le',out)
    assert pcm_count(out)==c['audioSamples']
    c['gainTrimDb']=gain
def join(paths,out):
    with wave.open(str(out),'wb') as joined:
        joined.setparams((2,3,HZ,0,'NONE','not compressed'))
        for p in paths:
            with wave.open(str(p),'rb') as ch:
                while data:=ch.readframes(HZ):
                    joined.writeframesraw(data)
def encode(src,dst):
    ff('-i',src,'-map','0:a:0','-c:a','aac','-profile:a','aac_low','-aac_coder','fast','-b:a','192k',
       '-ar','48000','-ac','2','-movie_timescale','48000','-movflags','+faststart',dst)
    streams=probe(dst)
    assert len(streams)==1
    a=streams[0]
    assert a['codec_name']=='aac' and a['profile']=='LC' and a['channels']==2 and int(a['sample_rate'])==HZ
    assert float(a['start_time'])==0 and a['time_base']=='1/48000' and int(a['duration_ts'])==pcm_count(src),a
    return int(a['bit_rate'])
def assemble(z):
    WORK.mkdir(exist_ok=True)
    clips=[MASTER/c['audioFile'] for c in z['chapters']]
    for margin in (3.15,3.75):
        for c in z['chapters']:
            stem=c['id']
            assert c['tempo']==read(MASTER/c['wordFile'])['timeScale']==1
            c.update(normalized(stem,margin))
            print(stem,c['normalization'],c['normalizedEbu'],flush=True)
        trim=0.
        for attempt in range(5):
            for c,out in zip(z['chapters'],clips):
                chapter_audio(c,WORK/(c['id']+'.wav'),out,trim)
            join(clips,MASTER/WAV)
            assert pcm_count(MASTER/WAV)==z['totalFrames']*SPF
            bitrate=encode(MASTER/WAV,MASTER/AAC)
            wav,aac=ebu(MASTER/WAV),ebu(MASTER/AAC)
            print('trim',trim,'PCM',wav,'AAC',aac,'bps',bitrate,flush=True)
            if max(wav[1],aac[1])>-2.3:
                break
            if wav[0]==aac[0]==-16:
                for c,p in zip(z['chapters'],clips):
                    c['ebuLufsTruePeakLra']=ebu(p)
                z['audio']=dict(masterWavEbuLufsTruePeakLra=wav,aacEbuLufsTruePeakLra=aac,
                    waveFile=WAV,aacFile=AAC,sampleRateHz=HZ,channels=2,bitDepth=24,samples=pcm_count(MASTER/WAV),
                    source='Eight complete Lily chapter reads at 1.00×. Pause edits are documented per chapter.',
                    processing=COMP+', delay-compensated peak guard at 192 kHz, linear two-pass loudnorm',
                    mp4Codec='AAC-LC',encoder='FFmpeg fast',targetBitRate=192000,bitRate=bitrate,tempo=1.0)
                return
            trim+=round(-16-(wav[0]+aac[0])/2,4)
    raise RuntimeError('Final loudness or peak outside delivery limits')

def audition(z):
    # Short final checks for each join and the dictated reply.
    regions=[]
    for c in z['chapters'][1:]:
        cut=c['startFrame']*SPF
        regions.append((cut-HZ,cut+HZ))
    r=z['steps'][72]
    regions.append((r['startFrame']*SPF-HZ,r['endFrame']*SPF+HZ))
    clips=[]
    for a,b in regions:
        clips.append(ff('-ss',str(a/HZ),'-i',MASTER/AAC,'-t',str((b-a)/HZ),'-map','0:a:0','-f','f32le','-'))
    listen('joins',(bytes(384*250)).join(clips),name='master-joins')

if __name__=='__main__':
    require_lock()
    original()
    z=read(MASTER/SYNC)
    assemble(z)
    save(MASTER/SYNC,z)
    audition(z)
