from wavecheck import *
import cmath
N=512
weights=[.5-.5*math.cos(2*math.pi*i/(N-1)) for i in range(N)]
bitrev=[int(f"{i:09b}"[::-1],2) for i in range(N)]
twiddles=[cmath.exp(-2j*math.pi*i/N) for i in range(N//2)]

def bins(pcm,ms):
    x=array.array('f',pcm[(ms*48-N)*8:(ms*48+N)*8])[::2]
    q=[(x[2*i]+x[2*i+1])*.5*weights[i] for i in bitrev]
    h=1
    while h<N:
        for j in range(h):
            tw=twiddles[j*(N//h//2)]
            for a in range(j,N,h*2):
                v=q[a+h]*tw
                q[a],q[a+h]=q[a]+v,q[a]-v
        h*=2
    return [abs(z)**2/N**2 for z in q[:N//2]]

def inspectbands(pcm,a,b,stride):
    hz=[0,400,850,1250,1800,2300,3000,3700,4800,7000,11500]
    indices=[round(h*N/24000) for h in hz]
    prev=None
    print('ms',*hz[1:],'relative band levels dB, peak bins HZ and distance vs previous')
    for ms in range(a,b,stride):
        bns=bins(pcm,ms)
        levels=[sum(bns[p:q]) for p,q in zip(indices,indices[1:])]
        norm=[math.sqrt(x/sum(bns)) for x in bns]
        diff=0 if prev is None else math.sqrt(sum((x-y)**2 for x,y in zip(norm,prev)))
        pks=[round(k*24000/N) for k in sorted([j for j in range(2,200) if bns[j-1]<bns[j]>bns[j+1]],key=lambda j:-bns[j])[:4]]
        print(ms,'%3d'%db(math.sqrt(sum(bns))),' '.join(f'{round(10*math.log10(max(1e-10,v/max(levels)))):3d}' for v in levels),str(pks),round(diff,2))
        prev=norm

if __name__=='__main__':
    t,pcm,chars=source(8)
    for pair in sys.argv[1:]:
        inspectbands(pcm,*map(int,pair.split('-')))
