from pathlib import Path
exec(Path('spectral.py').read_text().split('aac=pcm')[0])
i=8
c=z['chapters'][i-1]
offset=(c['startFrame']*1600)%1024
print('pad',offset)
dry=Path(f'read{i}.raw').read_bytes()
g=specs(dry,960)
j=specs(pcm(S/c['audioFile'])[c['leadSamples']*8:][:len(dry)],960)
for mode in ['','-aac_ms 1','-aac_pns 0','-aac_ms 1 -aac_pns 0','-aac_coder fast','-aac_ms 1 -aac_coder fast','-aac_tns 0 -aac_pns 0','-aac_ms 1 -aac_tns 0 -aac_pns 0']:
 ff('-i',S/c['audioFile'],'-af',f'adelay={offset}S:all=1','-c:a','aac','-b:a','192k',*mode.split(),'qa/compare.m4a')
 raw=pcm('qa/compare.m4a')[(c['leadSamples']+offset)*8:][:len(dry)]
 k=specs(raw,960)
 d=[(dist(g[n][0],k[n][0]),dist(j[n][0],k[n][0])) for n in range(len(g)) if g[n][1]>10]
 print(mode,[round(st.median(t),4) for t in zip(*d)],probe('-show_entries','stream=bit_rate','qa/compare.m4a')['streams'][0],flush=True)
