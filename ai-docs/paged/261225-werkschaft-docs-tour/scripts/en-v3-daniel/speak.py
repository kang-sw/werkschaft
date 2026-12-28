from base import *
import http.client,base64,concurrent.futures
def readkey():
 key=os.environ.get("OPENROUTER_API_KEY","").strip()
 if not key:
  raise RuntimeError("OPENROUTER_API_KEY environment variable is required")
 return key
def make(take):
 assert re.fullmatch(r'ch0[1-8]-t[1-7]',take)
 plan=load(R/(take+'.plan.json'))
 line=plan['input']
 if take!='ch01-t1' and not take.startswith('ch01-'):assert Path('qa/first-ok').is_file()
 assert sha(OUT/'document.html')==original
 assert not (R/(take+'.sent')).exists()
 assert not (R/(take+'.mp3')).exists()
 assert len(list(R.glob('*.sent')))<14
 mode='word'
 obj=dict(model='elevenlabs/eleven-v4',voice='daniel',input=line,response_format='mp3',timestamp_granularities=[mode])
 stage='credential'
 try:
  key=readkey()
  stage='connect'
  con=http.client.HTTPSConnection('openrouter.ai',timeout=110)
  con.connect()
  stage='post'
  with (R/(take+'.sent')).open('x') as h:h.write(str(len(line)))
  con.request('POST','/api/v1/audio/speech',json.dumps(obj).encode(),{'Content-Type':'application/json','Authorization':'Bearer '+key})
  del key
  stage='response'
  r=con.getresponse()
  if r.status!=200:return (take,len(line),r.status)
  stage='parse'
  out=json.loads(r.read())
  mp3=base64.b64decode(out['audio'],validate=True)
  assert len(mp3)>10000 and (mp3.startswith(b'ID3') or mp3[0]==255)
  data={k:out[k] for k in ('words','characters') if out.get(k)}
  assert data
  stage='write'
  (R/(take+'.mp3')).write_bytes(mp3)
  save(R/(take+'.json'),data)
  return (take,len(line),len(mp3),[(k,len(v),v[-1]['end']) for k,v in data.items()])
 except Exception as err:return (take,stage,type(err).__name__)
 finally:
  if 'con' in locals():con.close()
if __name__=='__main__':
 with concurrent.futures.ThreadPoolExecutor(max_workers=3) as pool:
  for result in pool.map(make,sys.argv[1:]):print(result,flush=True)
