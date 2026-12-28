"""Offline onset proposals. Listen to each cut and inspect RMS before freezing."""
import sys
from pathlib import Path
sys.path.insert(0, str(Path(__file__).resolve().parent))
from base import *
import argparse, array, bisect
from qa import DONE, decode, excerpt, ffmpeg, selected
from subtitles import template


def clearance():
    require(DONE.is_file() and (ROOT / "GO_LOCK").read_text().strip() == digest(DONE), "Need GO_LOCK")
    return load(DONE)


def acoustics(raw, pcm):
    # A 10 ms grid for RMS minima, plus sample-derived FFmpeg silence edges.
    samples = array.array("h", pcm)
    if sys.byteorder != "little":
        samples.byteswap()
    hop = RATE // 100
    db = []
    for start in range(0, len(samples), hop):
        buf = samples[start:start + hop]
        db.append(10 * math.log10(max(1, sum(v * v for v in buf) / len(buf)) / 32768**2))
    peak = sorted(db)[int(len(db) * .90)]
    threshold = max(-48, min(-32, round(peak - 20)))
    active = [i for i, level in enumerate(db) if level > threshold]
    require(active, "No audible speech detected")
    duration = len(samples) * 1000 // RATE
    head, tail = max(0, active[0] * 10 - 30), min(duration, (active[-1] + 1) * 10 + 50)
    logs = ffmpeg(raw, "-af", f"silencedetect=noise={threshold}dB:d=0.070").decode()
    gaps = []
    start_ms = None
    for side, time in re.findall(r"silence_(start|end): ([0-9.e+-]+)", logs):
        ms = round(float(time) * 1000)
        if side == "start":
            start_ms = ms
        elif start_ms is not None and ms > start_ms:
            gaps.append((start_ms, min(duration, ms)))
            start_ms = None
    return dict(durationMs=duration, rmsDb=db, thresholdDb=threshold, gaps=gaps, head=head, tail=tail)


def match(units, evidence, overrides):
    """Shortest monotonic path through likely syllable positions, silence gaps and local minima."""
    spoken = [u for u in units if u["syllables"]]
    db, threshold = evidence["rmsDb"], evidence["thresholdDb"]
    allowed = {"head", "tail"} | {u["key"] for u in spoken[1:]}
    require(isinstance(overrides, dict) and overrides.keys() <= allowed, "Unknown override")
    head = overrides.get("head", evidence["head"])
    tail = overrides.get("tail", evidence["tail"])
    require(type(head) is type(tail) is int and 0 <= head < tail <= evidence["durationMs"], "Head/tail")
    # Cumulative voiced time. Downweight fricatives less severely than long quiet pauses.
    integral = [0.]
    for d in db:
        integral.append(integral[-1] + 10 * min(1., max(.015, (d - threshold + 6) / 12)))

    def voiced(t):
        i, rem = divmod(t, 10)
        return integral[i] if rem == 0 else integral[i] + rem * (integral[i + 1] - integral[i]) / 10

    extent = voiced(tail) - voiced(head)
    scale = extent / sum(u["syllables"] for u in spoken)
    require(scale > 15, "Insufficient voiced material for chapter")
    pool = []
    for a, b in evidence["gaps"]:
        if head < a < b < tail:
            pool.append((a, b, "silence", .18 * max(0, 1 - (b - a) / 200)))
    for i in range(2, len(db) - 2):
        if (db[i] < db[i-1] and db[i] == min(db[i-2:i+3])
                and head < i * 10 < tail and db[i] > threshold - 12):
            t = i * 10 + 5
            pool.append((t, t, "rms", .45 + max(0, (db[i] - threshold) / 15)))

    def choices(u, target):
        if u["key"] in overrides:
            pair = overrides[u["key"]]
            require(isinstance(pair, list) and len(pair) == 2 and all(type(x) is int for x in pair)
                    and head < pair[0] <= pair[1] < tail, "Invalid manual boundary")
            return [(*pair, "manual", 0.)]
        location = bisect.bisect_left(integral, target) * 10
        options = []
        for a, b, method, penalty in pool + [(location, location, "ratio", 2.8)]:
            if not head < a <= b < tail:
                continue
            error = abs(voiced((a + b) // 2) - target)
            if error > max(1800, extent * .11):
                continue
            drift = error / max(550, extent * .035)
            options.append((a, b, method, drift**2 + penalty))
        return options

    paths = [(0., head, [])]
    cumulative = 0
    for i, u in enumerate(spoken):
        duration = scale * u["syllables"]
        cumulative += u["syllables"]
        target = voiced(head) + cumulative * scale
        final = i + 1 == len(spoken)
        candidates = [(tail, tail, "tail", 0.)] if final else choices(spoken[i+1], target)
        updated = []
        for left, right, kind, cost in candidates:
            best = None
            for total, prev, history in paths:
                if left - prev < (48 if u["step"]==72 else 120):
                    continue
                delta = (voiced(left) - voiced(prev) - duration) / max(110, duration * .25)
                score = total + cost + delta**2
                if best is None or score < best[0]:
                    best = (score, prev, history)
            if best:
                score, prev, history = best
                record = dict(**u, startMs=prev, endMs=left, nextMs=right, edge=kind,
                              predictedEndMs=bisect.bisect_left(integral, target) * 10)
                updated.append((score, right, history + [record]))
        require(updated, f"No monotone alignment at {u['key']}. Check overrides and audio.")
        paths = updated
    matched = min(paths, key=lambda path: path[0])[2]
    require([u["key"] for u in units] == [u["key"] for u in matched], "Cue order")
    return matched


def detail(pcm, a, b):
    """5 ms RMS, absolute peak, sign changes and first-difference RMS for consonant attacks."""
    samples = array.array("h", pcm)
    if sys.byteorder != "little":
        samples.byteswap()
    def db(power):
        return round(10*math.log10(max(power, 1)/32768**2), 1)
    rows = []
    for ms in range(a,b,5):
        x = samples[ms*24:(ms+5)*24]
        if len(x)<2:
            break
        rows.append([ms, db(sum(v*v for v in x)/len(x)), max(map(abs,x)),
                     sum((p<0)!=(q<0) for p,q in zip(x,x[1:])),
                     db(sum((q-p)**2 for p,q in zip(x,x[1:]))/(len(x)-1))])
    return rows


def analyze(cid, units, cfg, clips=False):
    path, r = selected(cid)
    require(r == clearance()["selected"][cid], "Take selection changed")
    raw = (path/"source.wav").read_bytes()
    pcm = decode(raw)
    features = acoustics(raw, pcm)
    if cfg:
        require(cfg["sourceSha256"]==r["sourceSha256"], "Stale manual alignment")
    cuts = cfg.get("boundaries", {})
    group = [u for u in units if STARTS[IDS.index(cid)]<=u["step"]<STARTS[IDS.index(cid)+1]]
    cues = match(group, features, cuts)
    result = dict(id=cid, sourceSha256=r["sourceSha256"], frames=r["frames"], cues=cues)
    evidence = sha(encoded(result))
    explicit = all(x["key"] in cuts for x in cues if x["step"]==72)
    reviewed = (explicit and cfg.get("checkedAudioAndWaveformSha256")==evidence and
                all(x["edge"]!="ratio" for x in cues) and bool(cfg.get("notes")))
    result.update(alignmentSha256=evidence, reviewed=reviewed, gaps=features["gaps"],
                  thresholdDb=features["thresholdDb"], rmsDb10ms=[round(v,1) for v in features["rmsDb"]])
    save(WORK / "align" / (cid+".json"), result)
    if clips:
        for c in cues:
            a, b = c["startMs"]*24, c["endMs"]*24
            excerpt(ROOT/"listen"/cid/(c["key"]+".b64"), pcm, a, b)
            excerpt(ROOT/"listen"/cid/(c["key"]+"-edge.b64"), pcm, max(a-24000,0), min(a+24000,r["frames"]))
        if cid=="ch08":
            s = [x for x in cues if x["step"]==72]
            save(WORK/"dictation-detail.json", detail(pcm,max(0,s[0]["startMs"]-800),s[-1]["endMs"]+800))
    print(cid, r["sourceSha256"], evidence, "verified" if reviewed else "pending")
    for c in cues:
        print(c["key"], c["startMs"], c["endMs"], c["nextMs"]-c["endMs"], c["edge"], c["spokenKo"])
    return result


def main():
    p = argparse.ArgumentParser()
    p.add_argument("chapters", nargs="*")
    p.add_argument("--clips", action="store_true")
    p.add_argument("--detail", type=int, nargs=2, metavar=("FIRST_MS","LAST_MS"))
    a = p.parse_args()
    clearance()
    units, _ = template(inputs()[2])
    cfg = load(ROOT/"overrides.json")
    require(cfg.keys() <= set(IDS), "Invalid chapter override")
    for cid in a.chapters or IDS:
        require(cid in IDS, "Chapter required")
        if a.detail:
            path, _ = selected(cid)
            for row in detail(decode((path/"source.wav").read_bytes()), *a.detail):
                print(*row)
        else:
            analyze(cid, units, cfg.get(cid, {}), a.clips)


if __name__=="__main__":
    main()
