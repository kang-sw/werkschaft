"""Independent check of installed production artifacts, then bounded scratch cleanup."""
from base import *
import wave
root=HERE/'stage2'
backup=HERE/'backup-pre-ch0708-fix'
old=backup/V.name
movie='werkschaft-tour-ja-v3-lily.mp4'
proof=load(root/'qa/verified.json')
report=load(root/'stage2-report.json')
installed=load(V/SYNC.name)
prior=load(old/SYNC.name)
assert installed['chapters'][:6]==prior['chapters'][:6] and installed['steps'][:60]==prior['steps'][:60]
assert sha(V/movie)==proof['hash']=='f06cb715032dbb65af04d6c9676ffbeea054d816cc2b6c2d2b969d939bf10abe'
assert sha(V/SYNC.name)==proof['manifest']=='5bbcd36008fa8834afd197ab77aa3d823553687a4e0fd2d0061759a0404d9b8f'
assert sha(COMPANION)=='89de6f7744733bb7c69416082b0694cf6381e8c9bdea139ebb1b9789570351f6'
assert sha(D/'document.html')==sha(D/'preview/index.html')==installed['documentSha256']
assert sha(V/'poster-ja-v3.jpg')==sha(V/'werkschaft-tour-ja-v3-poster.jpg')
assert sha(V/'SHA256SUMS.txt')==report['checksums']
txt=sp.check_output(['shasum','-a','256','-c','SHA256SUMS.txt'],cwd=V,text=True)
checks=txt.splitlines()
assert len(checks)==29 and all(k.endswith(': OK') for k in checks)
assert {k[:-4] for k in checks}==set(report['files'])
assert all(sha(V/p)==h for p,h in report['files'].items())
print('29/29 independent checksums')
print(txt)
cut=installed['chapters'][6]['startFrame']
assert cut==8218
for j in range(1,7):
    for ext in ('json','wav'):
        rel=f'chapters/ch{j:02d}.'+ext
        assert sha(old/rel)==sha(V/rel)
with wave.open(str(V/WAV),'rb') as new,wave.open(str(old/WAV),'rb') as prev:
    assert new.getnframes()==17980800
    for start in range(0,cut*SPF,HZ):
        n=min(HZ,cut*SPF-start)
        assert new.readframes(n)==prev.readframes(n)
def packet_sigs(p,selector):
    buf=sp.check_output(['ffprobe','-v','error','-select_streams',selector,'-show_packets','-show_data_hash','sha256',
        '-show_entries','packet=pts,dts,duration,data_hash','-of','json',p])
    return [(x['pts'],x['dts'],x['duration'],x['data_hash']) for x in json.loads(buf)['packets']]
a=packet_sigs(V/movie,'a:0')
assert len(a)==17561 and a==packet_sigs(MASTER/AAC,'a:0')
assert a[-1][0]+a[-1][2]==17980800
v=packet_sigs(V/movie,'v:0')
assert len(v)==11238 and sorted(x[0] for x in v)==list(range(0,11238000,1000))
v0=packet_sigs(old/movie,'v:0')
a0=packet_sigs(old/movie,'a:0')
assert len(v0)==11187
print('Unchanged 1–6 WAV prefix',cut*SPF,'samples and first 60 step timings. MP4 AAC matches 17561/17561 master packets.')
print('Video packet matches through ch06',sum(x==y for x,y in zip(v0[:cut],v[:cut])),'of',cut)
print('AAC packet matches through ch06',sum(x==y for x,y in zip(a0,a) if x[0]+x[2]<=cut*SPF),'of',sum(x[0]+x[2]<=cut*SPF for x in a0))
print('final movie bytes', (V/movie).stat().st_size,'SHA',sha(V/movie),'poster',sha(V/'poster-ja-v3.jpg'),'production',sha(V/'production-check.md'),'companion',sha(COMPANION))
print('sync',sha(V/SYNC.name),'checksums',sha(V/'SHA256SUMS.txt'))
print('installed metadata',installed['video'],installed['audio']['aacEbuLufsTruePeakLra'],installed['audio']['durationDeltaMs'])
assert installed['steps'][72]['wordAppearanceFrames']==[10476,10492,10508,10541,10551,10573,10584]
assert installed['video']['posterFrame']==11232
assert all(c['tempo']==1 for c in installed['chapters'])
if sys.argv[1:]==['CLEAN_CAPTURE']:
    qa=root/'qa'
    to_remove=[*qa.glob('*.png'),*qa.glob('preflight/*.png'),*qa.glob('*.b64'),*root.glob('chapter-?.mp4'),root/'draft'/movie]
    assert len(list(root.glob('chapter-?.mp4')))==8 and sha(root/'draft'/movie)==sha(V/movie)
    assert all(p.is_file() and p.resolve()==p and p.is_relative_to(root) for p in to_remove)
    count=sum(p.stat().st_size for p in to_remove)
    for p in to_remove:p.unlink()
    assert not list(root.rglob('*.png')) and not list(root.rglob('*.mp4'))
    print('Cleaned',len(to_remove),'temporary scratch images, auditions and renders, bytes',count)
