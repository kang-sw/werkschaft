"""Beat 1 self-check. No credentials, sockets, API jobs, real audio, deck or output writes."""
import sys
from pathlib import Path
sys.path.insert(0, str(Path(__file__).resolve().parent))
from base import *
import array, io, tempfile, unittest, wave
from unittest.mock import patch


def block(event,args):
    if event.startswith("socket.") or (event=="open" and str(args[0]).endswith(".env")):
        raise AssertionError("Offline-only check")


sys.addaudithook(block)
import align, lock, master, publish, qa, subtitles, synth, timing


class TestStage(unittest.TestCase):
    def test_inputs(self):
        _, _, v = inputs()
        jobs = plan(v)
        self.assertEqual([r["characters"] for r in jobs.values()], [271,125,364,242,150,525,311,267])
        self.assertEqual(sum(c["syllables"] for c in jobs.values()),1572)
        self.assertAlmostEqual(sum(c["estimatedUsd"] for c in jobs.values()),.0755085)
        for c in jobs.values():
            self.assertEqual(json.loads(payload(c["input"])),
             dict(model=MODEL, voice=VOICE, instructions=STYLE, response_format="wav", input=c["input"]))
        for invalid in ("", "안녕\n", "안녕2", "안녕x", "안녕!", "안녕/해", "내레이션으로 읽어 주세요."):
            with self.assertRaises(ValueError):
                payload(invalid)

    def test_api_gate(self):
        jobs = plan(inputs()[2])
        with patch.object(Path,"read_text",return_value=DOC), patch.object(synth,"reservations",return_value=[]) as mock:
            with self.assertRaises(ValueError):
                synth.authorized_jobs(["ch01","ch02"],jobs,None)
            with self.assertRaises(ValueError):
                synth.authorized_jobs(["ch02"],jobs,None)
            self.assertEqual(len(synth.authorized_jobs(["ch01"],jobs,None)),1)
            mock.return_value = [None]*14
            with self.assertRaisesRegex(ValueError,"Hard limit"):
                synth.authorized_jobs(["ch01"],jobs,"first")
        self.assertFalse((ROOT/"GO_API").exists() or (ROOT/"GO_LOCK").exists() or TAKES.exists())

    def test_schedule(self):
        d,m,v = inputs()
        units,groups = subtitles.template(v)
        self.assertEqual((len(units),len(groups)),(110,93))
        out,origin,allmarks = [],0,{}
        for cid,c in plan(v).items():
            t,cues = 60,[]
            for u in units:
                if c["firstStep"]<=u["step"]<=c["lastStep"]:
                    e=t+u["syllables"]*170
                    cues.append(dict(u,startMs=t,endMs=e))
                    t=e+150
            rows=v["steps"][c["firstStep"]:c["lastStep"]+1]
            steps,marks,gaps,count,tail=timing.schedule(rows,cues,t*48,origin)
            self.assertEqual(count*SPF,5*SPF+t*48+sum(e["addedSamples"] for e in gaps)+tail)
            allmarks.update({x["key"]:x for x in marks})
            out.extend(steps)
            origin+=count
        tracks,files=subtitles.render(v,allmarks,timing.frame_ms(origin))
        self.assertEqual([t["default"] for t in tracks],[True,False])
        self.assertEqual(len(files),4)
        for f in files.values():
            self.assertEqual(f.count(b" --> "),93)
        z = dict(totalFrames=origin,steps=out)
        locked = lock.render(d,m,v,z)
        lock.verify(locked,z,node=False)
        self.assertEqual(len(lock.SCRIPTS.findall(d)),22)
        self.assertNotEqual(out[72]["voiceSync"],inputs()[2]["steps"][72]["voiceSync"])
        self.assertTrue(all(0<k["displayDelaySamples"]<=SPF for k in allmarks.values() if k["step"]==72))

    def test_audio_fixture(self):
        # Artificial speech-band impulses and a silent gap, no provider material.
        with tempfile.TemporaryDirectory(dir=ROOT) as tmp:
            path = Path(tmp)
            count = RATE*2
            raw = array.array("h",[0]*count)
            for i in range(900, count-1000):
                if abs(i-RATE)>2400:
                    raw[i] = ((i*9811)%4096)-2048
            with wave.open(str(path/"source.wav"),"wb") as w:
                w.setparams((1,2,RATE,0,"NONE",""))
                w.writeframes(raw.tobytes())
            data = (path/"source.wav").read_bytes()
            with self.assertRaises(ValueError):
                qa.decode(data[:-2])
            stats = qa.inspect_source(path)
            self.assertEqual((stats["fullScaleSamples"],stats["decodedSamples"]),(0,count*2))
            pcm = qa.decode(data)
            evidence = align.acoustics(data,pcm)
            cues = align.match([dict(key="s00.1",step=0,syllables=4),dict(key="s01.1",step=1,syllables=4)],evidence,{})
            self.assertLessEqual(abs(cues[1]["startMs"]-1100),10)
            dry = (path/"dry.f32le").read_bytes()
            e = dict(gapStartMs=950,gapEndMs=1050,afterStep=1,addedSamples=SPF)
            self.assertEqual(len(timing.insert_zeros(dry,[e],{})),len(dry)+SPF*8)
            c = dict(tempo=1.0,id="dry",readSha256=sha(dry),wordFile="test.json",leadSamples=SPF,
                     tailSamples=SPF,audioSamples=62*SPF,frameCount=62,audioFile="test.wav")
            save(path/"test.json",{"timeScale":1})
            with patch.object(master,"WORK",path), patch.object(master,"MASTER",path):
                norm = master.normalize(c)
                self.assertEqual(c["normalization"],"linear")
                master.write_chapter(c,norm,0)
                master.encode(path/"test.wav",path/"test.m4a",c["audioSamples"])
                self.assertLess(master.ebu("-i",path/"test.m4a")[1],0)


if __name__=="__main__":
    unittest.main(verbosity=2)
