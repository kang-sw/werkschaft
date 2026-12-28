"""Local-only contact prints from captured or decoded pictures."""
from stage2 import *
pf=read(Q/'preflight.json')
assert not pf['issues']
photos={s['global']:Q/'preflight'/s['image'] for s in pf['samples']}
appear=z['steps'][72]['wordAppearanceFrames']

def tile(name,frames,cols,rows,filters):
    assert all(f in photos for f in frames)
    files=[photos[f] for f in frames]
    feed=b''.join(p.read_bytes() for p in files)
    ff('-threads','2','-f','image2pipe','-framerate','30','-c:v','png','-i','pipe:0','-filter_threads','2','-vf',
       filters+f',tile={cols}x{rows}:padding=2:color=0x777777','-fps_mode','vfr','-threads','2',Q/(name+'-%02d.png'),feed=feed)
    print(name,frames)
    for n in range(1,math.ceil(len(frames)/(cols*rows))+1):
        assert (Q/(name+f'-{n:02}.png')).exists()

if sys.argv[1:]==['pre']:
    ends=[r['endFrame']-1 for r in z['steps']]
    shots=[ends[j] for j in [15,21,33,39]]+[4131]+ends[40:48]+ends[56:66]+ends[67:72]+[9103,9175,9236,9360,9420,9642]
    tile('pre',shots,2,4,'scale=704:396:flags=lanczos')
    tile('tagline',[4130,4131],1,2,'crop=980:340:470:325')
    tile('voices',appear+[9103],1,10,'crop=1300:86:310:480')
elif sys.argv[1:]==['post']:
    plan=read(Q/'picture-frames.json')
    photos={int(g):Q/name for g,name in plan['special'].items()}
    tile('triplet',[f+u for f in appear for u in (-1,0,1)],1,9,'crop=1300:86:310:480')
    tile('post',[4130,4131,4443 if 4443 in photos else plan['steps'][44],plan['steps'][46],plan['steps'][58],plan['steps'][65],plan['steps'][67],plan['steps'][68],9175,9236,plan['steps'][74],9642],2,3,'scale=768:432:flags=lanczos')
    tile('locked',[8675,8676,8677],1,3,'crop=884:395:982:66')
    tile('events',[f for f in sorted(photos) if 9100<f<=9175],2,4,'crop=1360:820:280:30,scale=680:410:flags=lanczos')
else:
    raise ValueError('pre or post')
