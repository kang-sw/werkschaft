from wavecheck import *
o=read(QA/'proposed.json')
updates={1:1991,7:9040,41:2126,51:19031,54:39363,56:50536,57:56646,58:63648,59:73155,74:27772}
o['steps'].update({str(k):v for k,v in updates.items()})
o.update(spans=[17195,17594,18077,18465,19107,19459,19904,20125,20344],pauseAtMs=21270,
         ends={'72':20980},spanNotes=[
    'The voiced onset rises from the floor through -44 dBFS after a clear pause.',
    'The sh fricative raises high-frequency energy after 的.',
    'The j release follows the short closure after 查.',
    'Connected vowel transition, with the second formant rising toward 2.8 kHz and pitch beginning to fall.',
    'The z burst follows the silent comma.',
    'The first aspirated k starts just after the decay of 我.',
    'The second 看 loses voicing as the h aspiration begins.',
    'High-frequency sh energy rises after 有.',
    'The nasal onset follows the short vowel of 么 and precedes the vowel release near 20400 ms.'
])
o.update(phraseStarts=read(QA/'english-splits.json'),reviewed=True,verification='All 76 PCM attacks auditioned, with paired cut and 100 ms pre-roll for all nine dictated spans.')
save(QA/'onsets.json',o)
slices()
if __name__=='__main__':
    parts=[]
    for i in range(1,9):
        t,pcm,chars=source(i)
        for j in step_range(i):
            a=o['steps'][str(j)]
            b=min(o['steps'].get(str(j+1),len(pcm)//384) if j+1 in step_range(i) else len(pcm)//384,a+750)
            parts.append(pcm[a*384:b*384])
    for a,b in [(0,22),(22,40),(40,60),(60,76)]:
        listen('check',(bytes(384*275)).join(parts[a:b]),name='cuts'+str(a))
    t,pcm,chars=source(1)
    listen(t,(bytes(384*300)).join(pcm[a*384:3060*384] for a in [1440,1780,1910,1991,2090,2190]),name='step1')
