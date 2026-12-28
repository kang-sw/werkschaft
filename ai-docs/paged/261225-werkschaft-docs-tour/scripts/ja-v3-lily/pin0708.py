from base import *
ORIG=HERE/'backup-pre-ch0708-fix'/'source'
FIX=HERE/'fix0708'
z=load(FIX/'master'/SYNC.name)
s=load(FIX/'stage1-report.json')
assert s['files'][SYNC.name]==sha(FIX/'master'/SYNC.name)
assert z['documentSha256']==s['deck']['document.html']
assert z['totalFrames']==11238 and z['durationSeconds']==374.6 and z['selectedCharacters']==2155
assert z['audio']['samples']==17980800 and z['audio']['aacEbuLufsTruePeakLra']==[-16.0,-3.3,3.0]
assert z['chapters'][7]['pauseEdits'][0]['sourceSample']==1282589
assert z['chapters'][7]['pauseEdits'][0]['addedSamples']==73600
assert z['steps'][72]['frameCount']==193 and z['steps'][72]['visualSettleMs']==5992
assert sum(c['sourceSeconds'] for c in z['chapters'])==367.2
def change(name,edits):
    src=(ORIG/name).read_text()
    for a,b in edits:
        assert a in src,(name,a)
        src=src.replace(a,b)
    (HERE/name).write_text(src.replace('GO_STAGE2_CAPTURE','GO_STAGE2_CH0708'))
pins=[(load(ORIG/'stage1-report.json')['files'][SYNC.name],sha(FIX/'master'/SYNC.name)),('11187','11238'),('372.9','374.6'),('10435,10628','10469,10662')]
change('stage2.mjs',pins+[(load(ORIG/'stage1-report.json')['deck']['document.html'],z['documentSha256'])])
change('stage2.py',pins+[
 ('ROOT=HERE/"stage2"','ROOT=HERE/"stage2"\nMARK=HERE/"fix0708"/"accepted.json"\nfrom rebuild0708 import stem as take'),
 ('assert sha(D/"document.html")==z["documentSha256"]',f'assert sha(D/"document.html")=="{z["documentSha256"]}"==z["documentSha256"]'),
 ('def keyframes():','def keyframes():\n    assert rows[-1]["endFrame"]-6==11232')])
change('verify.py',[('17_899_200','17_980_800'),('372.9','374.6'),('11187','11238'),('2147','2155'),('5970','5992'),('11181','11232')])
change('pictures.py',[('11181','11232')])
change('decoded.py',[('(346,12),(364,8.9)','(347,12),(365,9.6)')])
change('spectral.py',[('1218190','1282589')])
change('report.py',[
 ('6 min 12.900 s','6 min 14.600 s'),('2,147','2,155'),('11,181','11,232'),('372.900','374.600'),
 ('365.520','367.200'),
 ('Tier labels and provider names in chapter 7 and the commit graph and Wiki in chapter 8 retain English pronunciation.',
  'Japanese particles and phonetic spelling keep tier labels and provider names in the Japanese speech rhythm. The narrator reads コミットのグラフ and ウィキのページ in chapter 8. The visible labels and subtitle wording are unchanged.'),
 ('1,218,190','1,282,589'),('112.82','105.99'),('10,435','10,469'),('4,470','4,492'),('4,910','4,932'),('5,170','5,192'),('5,970','5,992'),('463.333','441.333'),
 ('Fourteen calls including six retakes used 3,825 characters at an estimated cost of $0.306.',
 'The original 14 calls and seven additional calls used 5,323 characters for an estimated $0.42584. The pronunciation revision accounted for $0.11984 across three short probes and four full chapter reads.')])
change('stage2_publish.py',[
 ('    assert set(contents(V))==set(source["files"])','''    prev=load(HERE/"backup-pre-ch0708-fix"/"lock-inputs.json")
    previous_files={OUT.name,*POSTERS,"production-check.md","SHA256SUMS.txt"}
    assert set(contents(V))==set(source["files"])|previous_files
    def check_prior():
        for name in previous_files:
            assert sha(V/name)==prev[V.name+"/"+name]
    check_prior()'''),
 ('    for f in extra+["SHA256SUMS.txt"]:\n        assert not (V/f).exists() and not (V/f).is_symlink()','    assert set(extra)|{"SHA256SUMS.txt"}==previous_files'),
 ('''    for f in extra:
        # An existing file must never be replaced with a newly generated asset.
        os.link(staged/f,V/f)
    assert sha(V/SYNC.name)==sha(SYNC)
    (staged/SYNC.name).replace(V/SYNC.name)
    os.link(staged/"SHA256SUMS.txt",V/"SHA256SUMS.txt")''','''    check_prior()
    assert sha(V/SYNC.name)==sha(SYNC)
    for f in extra+[SYNC.name,"SHA256SUMS.txt"]:
        (staged/f).replace(V/f)''')])
change('publish.py',[])
driver=HERE/'capture-and-verify.sh'
if not (ORIG/driver.name).exists():shutil.copy2(driver,ORIG/driver.name)
change(driver.name,[])
print('Capture authorization tag GO_STAGE2_CH0708 and pins ready.')
