"""Build the final local handoff. Preserve all Stage 1 bytes except the draft sync manifest."""
import sys
from pathlib import Path
sys.path.insert(0,str(Path(__file__).resolve().parent))
from video import *
from verify import atoms
import bisect

FRESH=[MOVIE,*POSTERS,CHECK]
TRANSFERS=FRESH+[SYNC,SUMS]
def files(root):
    assert root.resolve()==root
    result={}
    for path in root.rglob("*"):
        assert not path.is_symlink()
        if path.is_file(): result[str(path.relative_to(root))]=path
    return result

def checksums(paths):
    return ''.join(f'{digest(paths[k])}  {k}\n' for k in sorted(paths) if k!=SUMS)

def riff_bounds(path):
    with path.open("rb") as f:
        head=f.read(12)
        assert head[:4]==b"RIFF" and head[8:]==b"WAVE"
        size=path.stat().st_size
        while f.tell()<size:
            tag,n=struct.unpack('<4sI',f.read(8))
            if tag==b"data":return f.tell(),f.tell()+n
            f.seek(n+n%2,1)
    raise ValueError("No PCM")

# Text files, container metadata and all embedded subtitle packets are scanned in full.
# Only short email-like byte runs demonstrably inside a coded picture/sound packet or a
# paired stereo PCM payload can be dismissed as binary. Do not log the candidate strings.
MAIL=re.compile(rb'[a-zA-Z0-9._%+-]{1,64}@[a-zA-Z0-9.-]{1,255}\.[a-zA-Z]{2,}')
KEYS=(b"/Users/",b"/private/",b"/home/",b"/tmp/",b"C:\\Users\\",b"file://",b"localhost:",b"127.0.0.1:",
      b".ws-worktrees/",b"OPENROUTER_",b"Bearer ",b"sk-or-",b"api_key=",b"Authorization:",b"BEGIN PRIVATE KEY",
      b"xoxb-",b"ghp_",b"AKIA",b"ssh-ed25519 ",b"session_key=",b"access_token=",b"api-key:",b"apiKey=")
def sensitive(data,label):
    for j,token in enumerate(KEYS):
        if token in data: raise ValueError((label,"key or path pattern",j))
    if MAIL.search(data): raise ValueError((label,"email signature"))
def scan(paths):
    coincidences=[]
    for name,p in sorted(paths.items()):
        data=p.read_bytes()
        if p.suffix in [".mp4",".m4a",".jpg",".wav"]:
            meta=probev(p,"-show_streams","-show_format")
            meta['format'].pop('filename',None)
            sensitive(encoded(meta),name+" tags")
        else:
            data.decode("utf-8")
            sensitive(data,name)
            continue
        for j,token in enumerate(KEYS):
            if token in data: raise ValueError((name,"binary key or path pattern",j))
        packets=None
        for m in MAIL.finditer(data):
            if len(m[0])>9: raise ValueError((name,"long email pattern",m.start()))
            if p.suffix==".wav":
                start,end=riff_bounds(p)
                assert start<m.start()<m.end()<end
                point=start+(m.start()-start)//6*6
                for at in range(max(start,point-60),min(end,point+72),6):
                    assert data[at:at+3]==data[at+3:at+6]
                codec="stereo PCM"
            elif p.suffix in [".mp4",".m4a"]:
                if packets is None:
                    packets=sorted((int(r["pos"]),int(r["size"]),r["codec_type"]) for r in
                        probev(p,"-show_packets","-show_entries","packet=pos,size,codec_type")['packets'])
                    starts=[r[0] for r in packets]
                i=bisect.bisect_right(starts,m.start())-1
                assert i>=0
                offset,n,codec=packets[i]
                assert offset<=m.start()<m.end()<=offset+n and codec in ("video","audio")
                if p.suffix==".mp4":
                    assert digest(p)==load(QA/'verified.json')['sha']
            else:
                raise ValueError((name,"metadata candidate",m.start()))
            coincidences.append(dict(name=name,offset=m.start(),size=len(m[0]),payload=codec))
    print("Leak scan passed",len(paths),"files. Short binary payload matches",len(coincidences))
    if coincidences:print(coincidences)
    return coincidences

def verify_package():
    verify_intake(before=False)
    paths=files(OUTPUT)
    assert set(paths)==set(STAGE1["outputs"])|set(TRANSFERS) and len(paths)==36
    assert checksums(paths)==paths[SUMS].read_text()==(VROOT/SUMS).read_text()
    assert digest(paths[MOVIE])==load(QA/"verified.json")["sha"]
    assert digest(paths[POSTERS[0]])==digest(paths[POSTERS[1]])==load(QA/"pictures.json")["poster"]
    assert digest(paths[SYNC])==load(QA/"verified.json")["sync"]
    result=subprocess.run(["shasum","-a","256","-c",SUMS],cwd=OUTPUT,capture_output=True,check=True,
                          env={"PATH":os.environ["PATH"],"LC_ALL":"C","TMPDIR":str(VROOT)})
    lines=result.stdout.decode().splitlines()
    assert not result.stderr.strip() and len(lines)==35 and all(s.endswith(": OK") for s in lines)
    print(len(lines),"of",len(paths)-1,"verified, plus independent checksums-file hash")
    save(QA/"leaks.json",scan(paths))
    stats={k:dict(bytes=p.stat().st_size,sha256=digest(p)) for k,p in paths.items()}
    save(QA/"delivery.json",stats)
    print("PACKAGE",len(paths),"files",sum(r['bytes'] for r in stats.values()),"bytes")
    for name in TRANSFERS:print(name,stats[name])

def install():
    verify_intake()
    proof=load(QA/"verified.json")
    assert proof["sha"]==digest(FINAL)==load(QA/"pictures.json")["movie"]
    assert proof["sync"]==digest(VROOT/SYNC)
    assert (QA/"approved-pictures").read_text().strip()==digest(QA/"pictures.json")
    paths=files(OUTPUT)
    for name in TRANSFERS:paths[name]=VROOT/name
    (VROOT/SUMS).write_text(checksums(paths))
    assert len(paths)==36
    scan(paths)
    assert all((OUTPUT/k).exists()==(k==SYNC) for k in TRANSFERS)
    assert digest(OUTPUT/SYNC)==STAGE1["outputs"][SYNC]
    temps=[]
    installed=[]
    try:
        for k in TRANSFERS:
            tmp=VROOT/("ready-"+k)
            assert not tmp.exists() and not tmp.is_symlink()
            with tmp.open("xb") as dest, (VROOT/k).open("rb") as src:
                shutil.copyfileobj(src,dest)
            tmp.chmod(0o644)
            temps.append(tmp)
            assert digest(tmp)==digest(VROOT/k)
        for k,tmp in zip(TRANSFERS,temps,strict=True):
            if k==SYNC:
                assert digest(OUTPUT/k)==STAGE1["outputs"][k]
                tmp.replace(OUTPUT/k)
            else:
                os.link(tmp,OUTPUT/k)
                tmp.unlink()
            installed.append(k)
        verify_package()
    except BaseException:
        for k in reversed(installed):
            if digest(OUTPUT/k)!=digest(VROOT/k): continue
            if k==SYNC:
                tmp=VROOT/"draft-restore.json"
                tmp.write_bytes(pinned(MASTER/SYNC,STAGE1["outputs"][SYNC]))
                tmp.replace(OUTPUT/k)
            else: (OUTPUT/k).unlink()
        raise
    finally:
        for tmp in temps:
            if tmp.exists(): tmp.unlink()

def cleanup():
    stats=load(QA/"delivery.json")
    assert set(stats)==set(files(OUTPUT))
    assert all(digest(OUTPUT/k)==v["sha256"] for k,v in stats.items())
    paths=list(PRE.glob("*.png"))+list(PICS.glob("*.png"))+list(VROOT.glob("chapter-?.mp4"))
    paths.extend([VROOT/"joined.mp4",FINAL])
    assert all(p.is_file() and p.resolve()==p and p.is_relative_to(VROOT) for p in paths)
    size=sum(p.stat().st_size for p in paths)
    for p in paths:p.unlink()
    print("Cleaned only intermediate video and PNG files",len(paths),size,"bytes. Logs and scripts retained.")

if __name__=="__main__":
    {"--install":install,"--verify":verify_package,"--cleanup":cleanup}[sys.argv[1]]()
