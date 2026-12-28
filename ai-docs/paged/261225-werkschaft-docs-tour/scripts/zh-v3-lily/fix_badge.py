"""Approved Step 2A correction to one CSS rule and its integrity pins."""
from base import *
from lock import check_files
import shutil
old_doc='8583b009444af9594d5c8afe4095a2ede08b05770efccb0423d77901835d81a6'
old_sync='52206260d4105f5de812884bdd5d022326512cb641cc333e6cce5bee250157e7'
backup=D/'locked-before-badge'
assert sys.argv[1:]==['approved'] and not backup.exists()
assert sha(DECK/FILES[0])==sha(DECK/FILES[1])==old_doc
assert sha(MASTER/SYNC)==sha(V/SYNC)==old_sync
assert all(sha(DECK/f)==h for f,h in read(LOCKED).items())
a=(DECK/FILES[0]).read_bytes()
key=b'#s06-just-ask-finale .nl6 span{'
insert=key+b'white-space:nowrap;'
assert a.count(key)==1 and insert not in a
b=a.replace(key,insert)
assert b.replace(insert,key)==a
assert re.findall(b'<script.*?</script>',a,re.S)==re.findall(b'<script.*?</script>',b,re.S)
assert embedded(a.decode())==embedded(b.decode())==read(DECK/FILES[2])
new_doc=hashlib.sha256(b).hexdigest()
orig=(MASTER/SYNC).read_bytes()
assert orig.count(old_doc.encode())==3
updated=orig.replace(old_doc.encode(),new_doc.encode())
obj=json.loads(orig)
obj['documentSha256']=new_doc
for f in FILES[:2]:
    obj['sourceHashes'][f]=new_doc
assert json.loads(updated)==obj
new_sync=hashlib.sha256(updated).hexdigest()
paths={DECK/FILES[0]:b,DECK/FILES[1]:b,MASTER/SYNC:updated,V/SYNC:updated}
for p,n,m in [(LOCKED,2,0),(D/'stage1-report.json',2,1),(D/'stage2.mjs',0,1),(D/'stage2.py',0,1)]:
    text=p.read_bytes()
    assert text.count(old_doc.encode())==n and text.count(old_sync.encode())==m
    paths[p]=text.replace(old_doc.encode(),new_doc.encode()).replace(old_sync.encode(),new_sync.encode())
assert read(D/'stage1-report.json')['companionSha256']==sha(D/'en-v3-subtitles'/'werkschaft-tour-en-zh-Hans.vtt')
for p in paths:
    assert p.resolve()==p
    dest=backup/(p.relative_to(T) if p.is_relative_to(T) else p.relative_to(D))
    dest.parent.mkdir(parents=True,exist_ok=True)
    shutil.copy2(p,dest)
    assert sha(p)==sha(dest)
for p,data in paths.items():
    p.write_bytes(data)
    assert p.read_bytes()==data
assert read(LOCKED)==obj['sourceHashes']=={f:sha(DECK/f) for f in PINS}
assert new_doc==sha(DECK/FILES[0])==sha(DECK/FILES[1])
assert new_sync==sha(MASTER/SYNC)==sha(V/SYNC)
assert sha(BACKUP/'document.html')==DOC
check_files(DECK,obj,syntax=True)
save(backup/'correction.json',dict(oldDoc=old_doc,newDoc=new_doc,oldSync=old_sync,newSync=new_sync))
print('Only white-space:nowrap added, no HTML content, JSON or script changes in deck. Revalidated 76 timings.')
print('Lock',old_doc,'->',new_doc,'\nSchedule pins',old_sync,'->',new_sync)
