from master import *
B=OUT/'.backup-v3-pre-tts'
checks=load('inputs.json');final=load('locked-inputs.json')
def verify_inputs():
 for f,h in checks.items():assert sha(B/f)==h and not (B/f).stat().st_mode&0o222
 for f,h in final.items():assert sha(OUT/f)==h
 assert final['document.html']==final['preview/index.html']==z['documentSha256']
 assert sha(OUT/'voiceover-script.json')==man['voiceoverScript']['sha256']
 assert json.loads(re.search(r'id="mg-narration-manifest">(.*?)</script>',(OUT/'document.html').read_text())[1])==man
 assert all(man['steps'][j]['en']==load(B/'voiceover-script.json')['steps'][j]['en']==row['en'] for j,row in enumerate(src))
 assert sum(a['ko']!=b['ko'] for a,b in zip(src,load(B/'voiceover-script.json')['steps']))==55
 old=load('guard.json')
 now={str(p.relative_to(OUT)):sha(p) for root in ('video-en-v1.3.1-daniel','release-v0.57.0-staging') for p in sorted((OUT/root).rglob('*')) if p.is_file()}
 assert old==now and len(old)==42
 print('Locked source and backup OK. Preserved former release files',len(now))
def files(root):
 return sorted(p.relative_to(root) for p in root.rglob('*') if p.is_file())
def scan(root,paths):
 keys=[b'/Users/',b'/private/',b'/tmp/',b'/home/',b'file://',b'C:\\Users\\',b'localhost:',b'.ws-worktrees/',b'OPENROUTER_',b'Bearer ',b'sk-or-',b'api_key=',b'Authorization:',b'BEGIN PRIVATE KEY',b'xoxb-',b'ghp_']
 mail=re.compile(rb'[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}')
 for p in paths:
  b=(root/p).read_bytes()
  for j,key in enumerate(keys):
   if key in b:raise ValueError(('path or key signature',p,j))
  for m in mail.finditer(b):
   if p.suffix=='.mp4':
    packets=probe('-show_packets','-show_entries','packet=codec_type,pos,size',root/p)['packets']
    packet=next(x for x in packets if int(x['pos'])<=m.start() and m.end()<=int(x['pos'])+int(x['size']))
    assert packet['codec_type'] in ('audio','video') and len(m[0])<=9
    assert sha(root/p)==load('qa/verified.json')['hash']
    print('encoded packet binary coincidence',packet['codec_type'],m.start(),len(m[0]))
    continue
   if p.suffix!='.wav':raise ValueError(('email signature',p,m.start(),len(m[0])))
   import struct
   pos=12;start=None
   while pos<len(b):
    nm,n=struct.unpack_from('<4sI',b,pos)
    if nm==b'data':start=pos+8;end=start+n
    pos+=8+n+n%2
   assert start is not None and end==len(b) and start<m.start()<m.end()<end
   sample=(m.start()-start)//6
   assert len(m[0])<=9
   for k in range(start+6*sample-60,start+6*sample+72,6):assert b[k:k+3]==b[k+3:k+6]
   print('short PCM coincidence only',p,'offset',m.start(),'len',len(m[0]),'paired stereo samples verified')
 print('leak scan clean',len(paths))
def check(root):
 paths=files(root)
 assert len(paths)==27 and not any(x.is_symlink() for x in root.rglob('*'))
 assert sha(root/(name+'.mp4'))==load('qa/verified.json')['hash']
 response=sp.check_output(['shasum','-a','256','-c','SHA256SUMS.txt'],cwd=root).decode().splitlines()
 assert len(response)==26 and all(r.endswith(': OK') for r in response)
 print('26/26 checksums passed')
verify_inputs()
assert not V.exists() and not V.is_symlink()
paths=[p for p in files(S) if p.name!='SHA256SUMS.txt']
assert len(paths)==26
(S/'SHA256SUMS.txt').write_text(''.join(sha(S/p)+'  '+str(p)+'\n' for p in paths))
scan(S,files(S));check(S)
temp=OUT/'.en-v3-daniel-publish'
assert not temp.exists() and not temp.is_symlink()
shutil.copytree(S,temp)
for p in temp.rglob('*'):p.chmod(0o755 if p.is_dir() else 0o644)
temp.chmod(0o755)
check(temp)
assert not V.exists()
temp.rename(V)
verify_inputs()
check(V)
assert sha(V/'SHA256SUMS.txt')==sha(S/'SHA256SUMS.txt')
print('PUBLICATION',len(files(V)),sum((V/p).stat().st_size for p in files(V)))
for p in files(V):
 if len(p.parts)==1:print(p,(V/p).stat().st_size,sha(V/p))
