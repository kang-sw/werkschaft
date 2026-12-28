"""Verify scratch delivery, then add only new assets and the final sync file to the ZH directory."""
from stage2 import *

def files(root):
    assert root.resolve()==root and not any(p.is_symlink() for p in root.rglob('*'))
    return sorted(p.relative_to(root) for p in root.rglob('*') if p.is_file())

def scan(root,paths):
 keys=[b'/Users/',b'/private/',b'/tmp/',b'/home/',b'file://',b'C:\\Users\\',b'localhost:',b'.ws-worktrees/',b'OPENROUTER_',b'Bearer ',b'sk-or-',b'api_key=',b'Authorization:',b'BEGIN PRIVATE KEY',b'xoxb-',b'ghp_']
 mail=re.compile(rb'[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}')
 for p in paths:
  b=(root/p).read_bytes()
  for j,key in enumerate(keys):
   if key in b:raise ValueError(('path or key signature',p,j))
  for m in mail.finditer(b):
   if p.suffix in ('.mp4','.m4a'):
    packets=inspect('-show_packets','-show_entries','packet=codec_type,pos,size',root/p)['packets']
    packet=next(x for x in packets if int(x['pos'])<=m.start() and m.end()<=int(x['pos'])+int(x['size']))
    assert packet['codec_type'] in ('audio','video') and len(m[0])<=9
    assert sha(root/p)==manifest['artifactHashes'][str(p)]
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

def check(root,expected):
    assert set(files(root))=={Path(p) for p in expected}|{Path(CHECKSUM)}
    assert all(sha(root/p)==h for p,h in expected.items())
    assert load(root/CHECKSUM)==''.join(h+'  '+p+'\n' for p,h in sorted(expected.items()))
    print('Verified',len(expected),'checksums at',root.name)

if __name__=='__main__':
    assert sys.argv[1:] in ([],['deliver'])
    v=read(Q/'verified.json')
    assert sha(MP4)==v['hash'] and sha(S/SYNC)==v['manifest']
    manifest=read(S/SYNC)
    assert manifest['video']['file']==NAME
    assert set(manifest['artifactHashes'])==set(z['artifactHashes'])|{NAME,*POSTERS}
    assert manifest['steps']==z['steps'] and manifest['chapters']==z['chapters']
    for p,h in z['artifactHashes'].items():
        assert sha(V/p)==sha(MASTER/p)==h
        assert manifest['artifactHashes'][p]==h
    expected={**manifest['artifactHashes'],REPORT:sha(S/REPORT),SYNC:v['manifest']}
    assert len(expected)==29
    # The staged and original files form one logical delivery. Avoid cloning the PCM masters.
    additions=[NAME,*POSTERS,REPORT]
    assert all(sha(S/p)==expected[p] for p in additions)
    assert set(files(S)) in ({Path(p) for p in [*additions,SYNC]}, {Path(p) for p in [*additions,SYNC,CHECKSUM]})
    (S/CHECKSUM).write_text(''.join(h+'  '+p+'\n' for p,h in sorted(expected.items())),encoding='utf8')
    scan(V,[Path(p) for p in z['artifactHashes']])
    scan(S,files(S))
    if not sys.argv[1:]:
        print('Staged',len(expected)+1,'files. No destination writes.')
    else:
        if sha(V/SYNC)==SYNC_SHA:
            pins()
            assert S.stat().st_dev==V.stat().st_dev
            assert set(files(V))<={Path(p) for p in expected}|{Path(CHECKSUM)}
            for name in [*additions,CHECKSUM]:
                src_file,dst=S/name,V/name
                assert dst.resolve()==dst
                if dst.exists():
                    assert sha(dst)==sha(src_file)
                else:
                    with src_file.open('rb') as src_fd,dst.open('xb') as dst_fd:
                        shutil.copyfileobj(src_fd,dst_fd)
                    dst.chmod(0o644)
                    assert sha(dst)==sha(src_file)
            # Keep the immutable Stage 1 copy in master/. Install the final manifest last.
            staged=W/'verified-sync.json'
            shutil.copyfile(S/SYNC,staged)
            staged.chmod(0o644)
            assert sha(staged)==expected[SYNC] and sha(V/SYNC)==SYNC_SHA
            staged.replace(V/SYNC)
        check(V,expected)
        assert sha(V/CHECKSUM)==sha(S/CHECKSUM)
        assert sha(DECK/'document.html')==z['documentSha256']==sha(DECK/'preview/index.html')
        print('Delivered',len(files(V)),sum((V/p).stat().st_size for p in files(V)),'bytes')
        for p in [NAME,*POSTERS,REPORT,SYNC,CHECKSUM]:
            print(p,sha(V/p))
