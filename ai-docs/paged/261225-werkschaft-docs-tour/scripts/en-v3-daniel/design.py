from base import *
assert sha(OUT/'document.html')==original==sha(OUT/'preview/index.html')
assert (OUT/'document.html').stat().st_size==907781
assert json.loads(re.search(r'id="mg-narration-manifest">(.*?)</script>',(OUT/'document.html').read_text())[1])==man
assert sha(OUT/'voiceover-script.json')==man['voiceoverScript']['sha256']
assert len(src)==len(man['steps'])==76 and sum(len(s['en'].split()) for s in src)==675
assert not (OUT/'.backup-v3-pre-tts').exists() and not V.exists()
def audit():
 files=[OUT/f for f in ('document.html','preview/index.html','narration-manifest.json','voiceover-script.json','voiceover-script.md')]
 return {str(p.relative_to(OUT)):sha(p) for p in files}
def guard():
 return {str(p.relative_to(OUT)):sha(p) for root in ('video-en-v1.3.1-daniel','release-v0.57.0-staging') for p in sorted((OUT/root).rglob('*')) if p.is_file()}
for fn,f in [('inputs.json',audit),('guard.json',guard)]:
 v=f()
 if Path(fn).exists():assert v==load(fn)
 else:save(fn,v)
 print('checked',fn,len(v))
# Spell expansions as one entry per canonical, whitespace-delimited source token.
replace={'Werkschaft':'Workshaft','xlarge':'extra large','82.7':'eighty-two point seven','35':'thirty-five','95.3%':'ninety-five point three per cent','‘OK’':'okay','YAML':'yammel'}
tags={16:'[quickly]',25:'',26:'[dryly]',34:'',48:'',66:'[quickly]',74:'[warmly]'}
def spoken(w):
 for k,v in replace.items():w=w.replace(k,v)
 return w.replace('—',' — ').replace('…and','and').strip()
for i,(a,b) in enumerate(zip(starts,starts[1:]),1):
 text=[];tokens=[]
 for row in src[a:b]:
  j=row['step']
  assert row['chapter']==script['stats']['perChapter'][i-1]['chapter']
  assert man['steps'][j]['en']==row['en'] and row['en'] in (OUT/'voiceover-script.md').read_text()
  if tags.get(j):text.append(tags[j])
  for w in row['en'].split():
   if j==34 and w=='Simple':text.append('[dryly]')
   t=spoken(w)
   assert norm(t)
   text.append(t)
   tokens.append(dict(step=j,text=w,spoken=t))
 line=' '.join(text)
 assert norm(re.sub(r'\[\w+\]','',line))==''.join(norm(t['spoken']) for t in tokens)
 if i==8:assert [t['text'].strip('‘’') for t in tokens if t['step']==72]==[w['text'] for w in src[72]['voiceSync']['words']]
 print(i,len(tokens),len(line),line)
 save(R/(stem(i,1)+'.plan.json'),dict(input=line,tokens=tokens))
