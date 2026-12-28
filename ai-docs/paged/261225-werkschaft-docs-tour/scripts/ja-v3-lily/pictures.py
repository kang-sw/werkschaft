"""Decode every step sheet, the requested tight frames and a clean final poster."""
from stage2 import *
keys=keyframes()
special=spotframes()
assert len(keys)==len(set(keys))==76 and keys[-1]==11232
assert all(0<=f<z["totalFrames"] for f in special)
def select(ns):
    return "select='"+'+'.join(f'eq(n,{n})' for n in ns)+"'"
# Split once so the sheets, full-resolution evidence and JPEG share identical presentation timestamps.
filters=("[0:v]split=3[s][p][j];[s]"+select(keys)+",scale=448:252:flags=lanczos,tile=4x4[sheet];"
         "[p]"+select(special)+"[pics];[j]"+select([keys[-1]])+
         ",scale=in_color_matrix=bt709:out_color_matrix=bt601:in_range=tv:out_range=pc,format=yuvj444p[poster]")
ff("-threads","2","-i",OUT,"-filter_complex_threads","2","-filter_complex",filters,
   "-map","[sheet]","-fps_mode","vfr","-threads","2",CHECKS/"sheet-%02d.png",
   "-map","[pics]","-fps_mode","vfr","-threads","2",CHECKS/"mux-%02d.png",
   "-map","[poster]","-frames:v","1","-q:v","2","-threads","2","-update","1",DRAFT/POSTERS[0])
shutil.copyfile(DRAFT/POSTERS[0],DRAFT/POSTERS[1])
assert all((CHECKS/f"sheet-{i:02}.png").is_file() for i in range(1,6))
assert all((CHECKS/f"mux-{i:02}.png").is_file() for i in range(1,len(special)+1))
save(CHECKS/"picture-frames.json",dict(hash=sha(OUT),steps=keys,special=special,poster=keys[-1]))
print("Poster",keys[-1],"sheets 1–5, mux frames",special)
