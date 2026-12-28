"""Offline source QA, review ledger and lossless audio() windows."""
import sys
from pathlib import Path
sys.path.insert(0, str(Path(__file__).resolve().parent))
from base import *
import argparse, array, base64, io, struct, wave
LIMIT = 32 * 1024**2
DONE = ROOT / "api-done.json"


def ffmpeg(raw, *options):
    cmd = ["ffmpeg", "-nostdin", "-hide_banner", "-nostats", "-xerror", "-err_detect", "explode",
           "-protocol_whitelist", "pipe", "-f", "wav", "-i", "pipe:0", "-map", "0:a:0",
           *options, "-f", "null", "-"]
    return subprocess.run(cmd, input=raw, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE,
                          check=True, timeout=60, env={"PATH": os.environ["PATH"], "LC_ALL": "C"}).stderr


def decode(raw):
    # Candidate C emits RIFF PCM16 mono at 24 kHz. Reject truncated or ambiguous containers.
    require(44 < len(raw) <= LIMIT and raw[:4] == b"RIFF" and raw[8:12] == b"WAVE", "WAV header")
    require(struct.unpack_from("<I", raw, 4)[0] == len(raw) - 8, "RIFF length")
    offset = 12
    data_size = None
    fmt = None
    while offset < len(raw):
        require(offset + 8 <= len(raw), "Short chunk")
        name, size = struct.unpack_from("<4sI", raw, offset)
        offset += 8
        require(offset + size <= len(raw), "WAV length")
        if name == b"fmt ":
            require(fmt is None and size >= 16, "Invalid format chunk")
            fmt = struct.unpack_from("<HHIIHH", raw, offset)
        if name == b"data":
            require(data_size is None and size > 0 and size % 2 == 0, "Invalid PCM chunk")
            data_size = size
        offset += size + (size & 1)
    require(offset == len(raw) and fmt == (1, 1, RATE, RATE * 2, 2, 16) and data_size, "Unexpected WAV")
    with wave.open(io.BytesIO(raw), "rb") as w:
        frames = w.getnframes()
        pcm = w.readframes(frames)
        require(frames * 2 == len(pcm) == data_size and any(pcm), "Empty or incomplete PCM")
    require(not ffmpeg(raw, "-loglevel", "error").strip(), "FFmpeg decode")
    return pcm


def inspect_source(path):
    raw = (path / "source.wav").read_bytes()
    pcm = decode(raw)
    count = len(pcm) // 2
    p = probe(path / "source.wav")
    require(p["codec_name"] == "pcm_s16le" and int(p["sample_rate"]) == RATE and
            p["channels"] == 1 and int(p["duration_ts"]) == count, "Source probe")
    # Floating point keeps interpolation overshoots intact up to the peak guard.
    binary = ff("-protocol_whitelist", "pipe", "-f", "wav", "-i", "pipe:0", "-map", "0:a:0",
                "-af", "aformat=sample_fmts=flt,pan=stereo|c0=c0|c1=c0,aresample=48000",
                "-ac", "2", "-ar", "48000", "-f", "f32le", "pipe:1", data=raw)
    require(len(binary) == count * 16, "Native speed 48 kHz stereo length")
    dest = path / "dry.f32le"
    dest.write_bytes(binary)
    samples = array.array("h", pcm)
    if sys.byteorder != "little":
        samples.byteswap()
    peak = max(abs(min(samples)), max(samples))
    clips = sum(x in (-32768, 32767) for x in samples)
    return dict(sourceSha256=sha(raw), decodedSha256=sha(binary), frames=count, sampleRate=RATE,
                seconds=count/RATE, sourcePeakDbfs=round(20*math.log10(peak/32768), 4),
                fullScaleSamples=clips, channels=2, decodedRate=HZ, decodedSamples=count*2)


def reservations():
    return sorted(TAKES.glob("call-*"))


def selected(cid, n=None):
    options = []
    for path in reservations():
        if not (path / "result.json").is_file():
            continue
        r = load(path / "result.json")
        if r["id"] == cid and (n is None or r["attempt"] == n):
            if (path / "listening.json").is_file():
                r["listening"] = load(path / "listening.json")
            if n is not None or r.get("listening", {}).get("pass"):
                options.append((path, r))
    require(len(options) == 1, f"Need exactly one take for {cid}")
    path, r = options[0]
    require(r["status"] == "decoded" and r["http_status"] == 200 and
            r["requestSha256"] == load(ROOT / "plan.json")["chapters"][cid]["requestSha256"] and
            digest(path / "source.wav") == r["sourceSha256"] and digest(path / "dry.f32le") == r["decodedSha256"],
            "Invalid recording")
    if n is None:
        require(r["listening"]["sourceSha256"] == r["sourceSha256"] and
                not r["fullScaleSamples"], "Take QA failed")
    return path, r


def excerpt(path, pcm, a, b):
    require(0 <= a < b <= len(pcm)//2, "Bad listening clip bounds")
    wav = io.BytesIO()
    with wave.open(wav, "wb") as w:
        w.setparams((1, 2, RATE, 0, "NONE", ""))
        w.writeframes(pcm[a*2:b*2])
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(base64.b64encode(wav.getvalue()))


def listen(path, start, end):
    with wave.open(str(path / "source.wav")) as w:
        n = w.getnframes()
        pcm = w.readframes(n)
    lo, hi = round(start*RATE), n if end is None else round(end*RATE)
    require(0 <= lo < hi <= n, "Clip outside source")
    # 8 s of 24 kHz mono fits the text reader in a single base64 payload.
    parts = []
    for i, a in enumerate(range(lo, hi, 8*RATE)):
        b = min(a+8*RATE, hi)
        dest = ROOT / "listen" / path.name / f"{a}-{b}.b64"
        excerpt(dest, pcm, a, b)
        parts.append(dict(clip=str(dest.relative_to(ROOT)), first=a/RATE, last=b/RATE))
    print(json.dumps(parts))


def finish():
    require(not DONE.exists(), "Already closed")
    calls, picks = [], {}
    for cid in IDS:
        _, r = selected(cid)
        picks[cid] = r
    for path in reservations():
        r = load(path / "result.json")
        require(r["status"] != "decoded" or (path / "listening.json").is_file(), "Unreviewed take")
        calls.append(r)
    require(8 <= len(calls) <= LIMIT_CALLS, "Call limit")
    api = dict(provider="OpenRouter", model=MODEL, voice=VOICE, calls=len(calls),
               retries=len(calls)-8, characters=sum(r["characters"] for r in calls),
               instructionCharacters=len(STYLE)*len(calls),
               estimatedUsd=round(sum(r["estimatedUsd"] for r in calls), 7),
               estimatesForUnknownDurations=sum("seconds" not in r for r in calls))
    with DONE.open("xb") as f:
        f.write(encoded(dict(api=api, selected=picks, calls=calls)))
    print(api)
    for cid, r in picks.items():
        print(cid, r["attempt"], r["seconds"], r["fullScaleSamples"], r["listening"]["notes"])


def main():
    p = argparse.ArgumentParser(allow_abbrev=False)
    p.add_argument("action", choices=["listen", "pass", "reject", "finish"])
    p.add_argument("chapter", nargs="?", choices=IDS)
    p.add_argument("take", nargs="?", type=int)
    p.add_argument("--start", type=float, default=0)
    p.add_argument("--end", type=float)
    p.add_argument("--notes")
    a = p.parse_args()
    if a.action == "finish":
        return finish()
    require(a.chapter and a.take, "Chapter and take required")
    path, r = selected(a.chapter, a.take)
    if a.action == "listen":
        return listen(path, a.start, a.end)
    require(not DONE.exists() and a.notes and a.notes.strip(), "Listening notes required before close")
    require(a.action == "reject" or r["fullScaleSamples"] == 0, "Full-scale sample. Inspect and retake.")
    with (path / "listening.json").open("xb") as f:
        f.write(encoded({"sourceSha256":r["sourceSha256"], "notes":a.notes, "pass":a.action=="pass"}))


if __name__ == "__main__":
    main()
