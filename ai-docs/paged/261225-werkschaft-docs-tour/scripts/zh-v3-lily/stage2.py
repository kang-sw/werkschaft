"""Shared paths and contracts for the approved Stage 2 session only."""
from base import *
import shutil
from master import ebu
from publish import validate as validate_master, check_captions

assert os.environ.get('GO_STAGE2_CAPTURE')=='1', 'Needs explicit GO_STAGE2_CAPTURE'
W=D/'stage2'
Q=W/'qa'
S=W/'delivery'
NAME='werkschaft-tour-zh-v3-lily.mp4'
POSTERS=['werkschaft-tour-zh-v3-poster.jpg','poster-zh-v3.jpg']
POSTER_FRAME=9642
REPORT='production-check.md'
CHECKSUM='SHA256SUMS.txt'
MP4=S/NAME
CONCAT=W/'chapters.txt'
SYNC_SHA='dfb6564e933255a05209382a0cbe248f649f5964366d545e1778850279e71fcb'
TRACKS=[('zho','zh-Hans','简体中文',76),('eng','en','English',93),('kor','ko','한국어',76)]
assert sha(MASTER/SYNC)==SYNC_SHA
z=read(MASTER/SYNC)
assert z['documentSha256']==sha(DECK/'document.html')==sha(DECK/'preview/index.html')
assert (z['fps'],z['durationSeconds'],z['totalFrames'],z['audio']['samples'])==(30,321.6,9648,15436800)
assert len(z['chapters'])==8 and len(z['steps'])==76
assert (z['steps'][72]['startFrame'],z['steps'][72]['endFrame'],z['steps'][72]['motionRate'])==(8997,9176,1)
assert len(z['artifactHashes'])==24
assert z['sourceHashes']==read(LOCKED)
for i,(t,(code,locale,label,count)) in enumerate(zip(z['subtitleTracks'],TRACKS,strict=True)):
    stem='werkschaft-tour-zh-Hans-'+locale
    assert (t['language'],t['locale'],t['default'],t['cues'],t['srt'],t['vtt'])==(code,locale,i==0,count,stem+'.srt',stem+'.vtt')
assert all(p.resolve()==p for p in [V,DECK,W,Q,S,MASTER])
S.mkdir(parents=True,exist_ok=True)
Q.mkdir(parents=True,exist_ok=True)

def pins():
    assert sha(V/SYNC)==SYNC_SHA
    for f,h in z['artifactHashes'].items():
        assert (V/f).resolve()==V/f and sha(V/f)==sha(MASTER/f)==h,f
    for f,h in z['sourceHashes'].items():
        assert sha(DECK/f)==h,f
    for f,h in z['backupHashes'].items():
        assert sha(BACKUP/f)==h,f

def inspect(*args):
    return json.loads(sp.check_output(['ffprobe','-v','error','-of','json',*args]))

def packets(path,stream):
    return inspect('-select_streams',stream,'-show_packets','-show_data_hash','sha256',
                   '-show_entries','packet=data_hash,pts,dts,duration,flags',path)['packets']

def tags():
    args=['-metadata:s:a:0','language=zho','-metadata:s:a:0','handler_name=普通话']
    for i,(code,_,label,_) in enumerate(TRACKS):
        for key in ('language='+code,'handler_name='+label,'title='+label):
            args.extend([f'-metadata:s:s:{i}',key])
        args.extend([f'-disposition:s:{i}','default' if i==0 else '0'])
    return args

def capture_proofs():
    assert load(CONCAT)==''.join(f'file chapter-{k}.mp4\n' for k in range(8))
    pre=read(Q/'preflight.json')
    assert pre['syncSha']==SYNC_SHA and not pre['issues'] and pre['poster']==POSTER_FRAME
    assert pre['chaptersChecked']==[c['id'] for c in z['chapters']]
    assert {d['step'] for d in pre['samples']}==set(range(76))
    assert {4130,4131,POSTER_FRAME}<={d['global'] for d in pre['samples']}
    assert pre['dict']==read(Q/'dictation.json')
    for k,c in enumerate(z['chapters']):
        p=read(Q/f'capture-{k}.json')
        assert p['sha']==z['documentSha256'] and p['syncSha']==SYNC_SHA
        assert p['videoSha']==sha(W/f'chapter-{k}.mp4')
        assert p['workers']==p['threads']==2 and p['frames']==c['frameCount'] and not p['errors']

def picture_hash(*inputs):
    return ff(*inputs,'-map','0:v:0','-c:v','copy','-bsf:v','filter_units=remove_types=7|8',
              '-f','hash','-hash','sha256','-').decode().strip()

CONCAT_ARGS=['-f','concat','-auto_convert','0','-safe','1','-i',CONCAT]
FINAL_ARGS=['-video_track_timescale','30000','-movie_timescale','48000',
            '-colorspace','bt709','-color_primaries','bt709','-color_trc','bt709','-color_range','tv',
            *tags(),'-movflags','+faststart']
