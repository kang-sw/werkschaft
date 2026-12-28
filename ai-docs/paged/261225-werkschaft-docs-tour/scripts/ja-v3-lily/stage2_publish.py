"""Install only verified Stage 2 additions and the enriched sync manifest."""
from stage2 import *
import mmap

def checksum(paths):
    return "".join(f"{h}  {name}\n" for name,h in sorted(paths.items()))

def scan(path):
    # Check literal private paths and token prefixes throughout, including binary metadata.
    markers=[b"/Users/",b"/private/",b"/tmp/",b"/home/",b"file://",b"C:\\Users\\",b"localhost:",
             b".ws-worktrees/",b"OPENROUTER_",b"Bearer ",b"sk-or-",b"api_key=",b"Authorization:",
             b"BEGIN PRIVATE KEY",b"xoxb-",b"ghp_"]
    with path.open("rb") as f,mmap.mmap(f.fileno(),0,access=mmap.ACCESS_READ) as data:
        for i,marker in enumerate(markers):
            if data.find(marker)!=-1:
                raise ValueError(("Private path or token signature",path.name,i))
    if path.suffix in {".m4a",".mp4",".wav",".jpg"}:
        text=mini(inspect("-show_entries","format_tags:stream_tags",path))
    else:
        text=path.read_text()
    assert not re.search(r"[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[A-Za-z]{2,}",text),path.name

def publish():
    assert sys.argv[1:]==["GO_STAGE2_CH0708","install"]
    locked()
    assert HERE.stat().st_dev==V.stat().st_dev and not any(p.is_symlink() for p in V.rglob("*"))
    prev=load(HERE/"backup-pre-ch0708-fix"/"lock-inputs.json")
    previous_files={OUT.name,*POSTERS,"production-check.md","SHA256SUMS.txt"}
    assert set(contents(V))==set(source["files"])|previous_files
    def check_prior():
        for name in previous_files:
            assert sha(V/name)==prev[V.name+"/"+name]
    check_prior()
    proof=load(CHECKS/"verified.json")
    assert sha(OUT)==proof["hash"]==load(CHECKS/"spectral.json")["hash"]
    assert sha(DRAFT/SYNC.name)==proof["manifest"]
    assert sha(DRAFT/POSTERS[0])==sha(DRAFT/POSTERS[1])
    assert (DRAFT/"production-check.md").is_file()
    extra=[OUT.name,*POSTERS,"production-check.md"]
    assert set(contents(DRAFT))==set(extra+[SYNC.name])
    assert not any(p.is_symlink() for p in DRAFT.rglob("*"))
    assert set(extra)|{"SHA256SUMS.txt"}==previous_files
    paths={**source["files"],**{f:sha(DRAFT/f) for f in contents(DRAFT)}}
    assert len(paths)==29
    for f in paths:
        scan(DRAFT/f if (DRAFT/f).exists() else V/f)
    staged=ROOT/"pending"
    staged.mkdir(exist_ok=False)
    for f in extra+[SYNC.name]:
        shutil.copyfile(DRAFT/f,staged/f)
        assert sha(staged/f)==paths[f]
    (staged/"SHA256SUMS.txt").write_text(checksum(paths))
    locked()
    check_prior()
    assert sha(V/SYNC.name)==sha(SYNC)
    for f in extra+[SYNC.name,"SHA256SUMS.txt"]:
        (staged/f).replace(V/f)
    assert set(contents(V))==set(paths)|{"SHA256SUMS.txt"}
    check=sp.check_output(["shasum","-a","256","-c","SHA256SUMS.txt"],cwd=V,text=True).splitlines()
    assert len(check)==len(paths) and all(r.endswith(": OK") for r in check)
    assert all(sha(D/f)==h for f,h in source["deck"].items())
    save(ROOT/"stage2-report.json",dict(files=paths,checksums=sha(V/"SHA256SUMS.txt"),verified=proof))
    print("STAGE2_COMPLETE",len(paths),"checksums",sha(V/"SHA256SUMS.txt"),"MP4",sha(V/OUT.name))

if __name__=="__main__":
    publish()
