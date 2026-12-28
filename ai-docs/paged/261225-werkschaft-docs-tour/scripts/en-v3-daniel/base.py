from pathlib import Path
import hashlib,json,os,re,subprocess as sp,sys,math,shutil
os.umask(0o077)
D=Path(__file__).resolve().parent
os.chdir(D)
OUT=D.parents[1]
R=D/'raw'
S=D/'draft'
V=OUT/'video-en-v3-daniel'
name='werkschaft-tour-en-v3-daniel'
audio='voiceover-en-v3-daniel.wav'
starts=[0,16,22,34,40,48,60,66,76]
def load(p):return json.loads(Path(p).read_text())
def save(p,v):Path(p).write_text(json.dumps(v,indent=2,ensure_ascii=False)+'\n')
def sha(p):
 with Path(p).open('rb') as f:return hashlib.file_digest(f,'sha256').hexdigest()
def ff(*args,feed=None):return sp.check_output(['ffmpeg','-v','error','-nostdin','-y',*args],input=feed)
def probe(*args):return json.loads(sp.check_output(['ffprobe','-v','error',*args,'-of','json']))
def cname(i):return f'ch{i:02d}'
def stem(i,t):return cname(i)+f'-t{t}'
def norm(text):return re.sub('[^a-z0-9]','',text.lower())
script=load(OUT/'voiceover-script.json')
src=script['steps']
man=load(OUT/'narration-manifest.json')
original='d1771b27b12437b7834799f1c7afbf6879861c99e9af433199ff9efe9f0c984d'
