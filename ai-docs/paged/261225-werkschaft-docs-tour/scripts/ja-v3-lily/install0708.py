"""Install the approved offline lock. Retain the old movie until capture is separately authorized."""
from rebuild0708 import *
assert sys.argv[1:]==['GO_LOCK_CH0708']
old=load(OLD/'lock-inputs.json')
new=load(WORK/'stage1-report.json')
assert sha(COMPANION)==new['companionSha256']==BASE['companionSha256']
assert sha(OUT/SYNC.name)=='0c9067b1ab53f35ae056ad0094fb07eed72249fa530cd8f779928f148e408926'
assert sha(DECK/'document.html')==sha(DECK/'preview/index.html')=='6702612d7f76f195a7c3a1764be1987984f99f44ff272218067e6a687b915875'
assert all(sha(OLD/f)==h and sha(T/f)==h for f,h in old.items() if not f.startswith('source/'))
assert HERE.stat().st_dev==V.stat().st_dev==D.stat().st_dev
assert not (OLD/'original-stage2').exists()
assert sha(HERE/'stage2/stage2-report.json')==old['source/stage2/stage2-report.json']
staged=WORK/'install'
staged.mkdir(exist_ok=False)
batch=[]
def add(src,dst,h):
    assert dst.resolve()==dst and dst.is_file()
    assert src.is_file() and sha(src)==h
    p=staged/f'{len(batch):02d}'
    shutil.copyfile(src,p)
    p.chmod(dst.stat().st_mode&0o777)
    assert sha(p)==h
    batch.append((p,dst,h,sha(dst)))
for f,h in new['files'].items():
    if re.match(r'chapters/ch0[1-6]\.',f):
        assert sha(V/f)==sha(MASTER/f)==BASE['files'][f]==h
        continue
    assert sha(MASTER/f)==BASE['files'][f]
    add(OUT/f,MASTER/f,h)
    add(OUT/f,V/f,h)
for f,h in new['deck'].items():
    assert sha(D/f)==sha(STAGE/f)==BASE['deck'][f]
    assert sha(B/f)==load(HERE/'inputs.json')['deck-ja-v3/'+f]
    add(DECK/f,D/f,h)
    add(DECK/f,STAGE/f,h)
add(WORK/'stage1-report.json',HERE/'stage1-report.json',sha(WORK/'stage1-report.json'))
assert len(batch)==35
assert all(sha(dst)==was for _,dst,_,was in batch)
(HERE/'stage2').rename(OLD/'original-stage2')
for p,dst,h,was in batch:
    p.replace(dst)
    assert sha(dst)==h
assert all(sha(MASTER/f)==h==sha(V/f) for f,h in new['files'].items())
assert all(sha(D/f)==h==sha(STAGE/f) for f,h in new['deck'].items())
assert all(sha(V/f)==old[V.name+'/'+f] for f in ('production-check.md','SHA256SUMS.txt','werkschaft-tour-ja-v3-lily.mp4','poster-ja-v3.jpg','werkschaft-tour-ja-v3-poster.jpg'))
assert sha(COMPANION)==BASE['companionSha256']
z=load(V/SYNC.name)
assert lock.check((D/'document.html').read_text(),load(D/'narration-manifest.json'),script(),z,syntax=True)==21
assert load(V/SYNC.name)['steps'][:60]==SRC['steps'][:60]
print('Verified 25 locked audio, timing and subtitle files, 4 deck files, 21 scripts + embedded JSON, 12 preserved chapter files and unchanged EN companion.')
print('deck',new['deck'],'sync',sha(V/SYNC.name),'companion',sha(COMPANION))
print('frames',new['frames'],new['chapters'],new['duration'],'poster',new['frames']-6)
