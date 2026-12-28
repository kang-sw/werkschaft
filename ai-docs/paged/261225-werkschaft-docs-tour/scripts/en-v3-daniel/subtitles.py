from master import *
from itertools import groupby
def time(ms,d):
 s,ms=divmod(ms,1000);m,s=divmod(s,60);h,m=divmod(m,60)
 return f'{h:02}:{m:02}:{s:02}{d}{ms:03}'
def write(lang,cues):
 srt=[];vtt=[];prev=0
 assert ' '.join(r[lang] for r in src)==' '.join(x.replace('\n',' ') for a,b,x in cues)
 for j,(a,b,x) in enumerate(cues,1):
  assert prev<=a<b and x.count('\n')<=1 and max(map(len,x.split('\n')))<=42,(j,a,b,x)
  prev=b
  srt.append(f"{j}\n{time(a,',')} --> {time(b,',')}\n{x}\n\n")
  vtt.append(f"{time(a,'.')} --> {time(b,'.')}\n{x}\n\n")
 p=S/('werkschaft-tour-en-'+lang)
 p.with_suffix('.srt').write_text(''.join(srt))
 p.with_suffix('.vtt').write_text('WEBVTT\n\n'+''.join(vtt))
 print(lang,len(cues),min(b-a for a,b,x in cues),max(b-a for a,b,x in cues),max(len(l) for a,b,x in cues for l in x.splitlines()))
def wrap(text,lang):
 if len(text)<=(42 if lang=='en' else 31):return text
 choices=[]
 for match in re.finditer(' ',text):
  a,b=text[:match.start()],text[match.end():]
  if max(len(a),len(b))>42:continue
  cost=abs(len(a)-len(b))
  if a[-1] in ',.!?:…’':cost-=20
  if lang=='ko' and a[-1] in '는가면고죠요을':cost-=6
  if lang=='en' and a.lower().split()[-1] in 'a the on of to in at or and your an its for as with my this one which'.split():cost+=22
  if lang=='en' and b.lower().split()[0] in 'a the on of to in at or and your an its for as with my this one which'.split():cost-=4
  choices.append((cost,a+'\n'+b))
 assert choices,text
 return min(choices)[1]
merge={1:0,3:2,4:2,6:5,18:17,42:41,43:41}
breaks={10:['Too much'],11:['Ten times'],25:['Both cost'],33:['and you'],34:['Match the'],35:['and picking'],36:['keeping every'],37:['managing'],39:['Meet Werk'],46:['independent checks'],49:['Every card'],51:['The lead'],52:['The lead'],53:['Today,'],54:['‘Did you'],56:['Meanwhile'],57:['Scrolling up'],58:['Open questions','right beside'],60:['small, medium'],62:['shifts every'],65:['82.7 billion','at a 95.3%'],73:['follow-ups']}
# Keep each phrase boundary at a source word, even for typographic long dashes.
wraps={19:'what must',23:'what seemed',24:'tool calls',33:'at a fraction',36:'quickly gets',39:'into the system',44:'what you want',46:'handles all',47:'have a clear',49:['what’s in','one of three'],55:'before anything',57:'eight hundred',58:'stay together',61:'across Claude',62:'or catches',73:'handles the'}
koBreaks={58:'계속 갱신되는',60:'small, medium',61:'Claude',75:'로컬 우선'}
def breakline(j,text,lang):
 options=(wraps if lang=='en' else koBreaks).get(j,[])
 for b in options if isinstance(options,list) else [options]:
  if ' '+b in text and len(text)>42:
   t=text.replace(' '+b,'\n'+b,1)
   if max(map(len,t.splitlines()))<=42:return t
 return wrap(text,lang)
en=[];ko=[]
for c in z['chapters']:
 words=load(S/c['wordFile'])['words']
 for j,group in groupby(words,key=lambda x:merge.get(x['step'],x['step'])):
  g=list(group);t=' '.join(x['text'] for x in g)
  stops=[0]+[len(t[:t.index(sub)].split()) for sub in breaks.get(j,[])]+[len(g)]
  for a,b in zip(stops,stops[1:]):
   txt=' '.join(x['text'] for x in g[a:b])
   txt=breakline(j,txt,'en')
   en.append((g[a]['startMs'],g[b-1]['endMs'],txt))
   print(j,round((en[-1][1]-en[-1][0])/1000,2),txt.replace('\n',' / '))
for r in z['steps']:
 txt=breakline(r['step'],r['ko'],'ko')
 if '\n' in txt:print(r['step'],txt.replace('\n',' / '))
 ko.append((r['speechStartMs'],r['speechEndMs'],txt))
write('en',en)
write('ko',ko)
z['subtitleTracks']=[dict(language='eng',default=True,cues=len(en)),dict(language='kor',default=False,cues=len(ko))]
save(S/'sync-manifest.json',z)
