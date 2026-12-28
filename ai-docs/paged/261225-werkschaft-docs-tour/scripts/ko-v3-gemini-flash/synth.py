"""Offline unless explicitly authorized for Beat 2. No retries, redirects or secret logging."""
import sys
from pathlib import Path
sys.path.insert(0, str(Path(__file__).resolve().parent))
from base import *
import argparse, fcntl, http.client, ssl
from qa import DONE, LIMIT, reservations, inspect_source, selected

def read_key():
    key=os.environ.get("OPENROUTER_API_KEY","").strip()
    if not key:
        raise RuntimeError("OPENROUTER_API_KEY environment variable is required")
    return key


def exchange(body, key, result):
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    context.load_default_certs()
    conn = http.client.HTTPSConnection("openrouter.ai", timeout=180, context=context)
    try:
        conn.request("POST", "/api/v1/audio/speech", body=body,
                     headers={"Authorization": "Bearer " + key, "Content-Type": "application/json"})
        with conn.getresponse() as response:
            result["http_status"] = int(response.status)
            require(response.status == 200, "HTTP error")
            raw = response.read(LIMIT + 1)
            require(len(raw) <= LIMIT and key.encode() not in raw, "Unsafe response")
            return raw
    finally:
        conn.close()


def authorized_jobs(ids, jobs, retake):
    require(ids and len(ids) == len(set(ids)) and set(ids) <= set(IDS), "Explicit unique chapters required")
    require(not DONE.exists() and not BACKUP.exists() and not OUTPUT.exists(), "Closed API stage")
    require((ROOT / "GO_API").read_text().strip() == DOC, "Missing Beat 2 clearance")
    existing = reservations()
    require(len(existing)+len(ids) <= LIMIT_CALLS, "Hard limit would be exceeded")
    previous = [load(p / "reservation.json") for p in existing]
    if "ch01" in ids:
        require(ids == ["ch01"], "First chapter must be isolated")
    else:
        selected("ch01")
    planned = []
    for cid in ids:
        prior = [r for r in previous if r["id"] == cid]
        require(bool(prior) == bool(retake), "Use one explicit retake with reason only after a prior attempt")
        if prior:
            prev = TAKES / f"call-{prior[-1]['call']:02}"
            if (prev / "result.json").is_file() and load(prev / "result.json")["status"] == "decoded":
                require(not load(prev / "listening.json")["pass"], "Reject prior take before retake")
        require(not retake or (len(ids) == 1 and retake.strip()), "One surgical retake at a time")
        c = jobs[cid]
        body = payload(c["input"])
        require(sha(body) == c["requestSha256"], "Request mismatch")
        r = dict(id=cid, call=len(existing)+len(planned)+1, attempt=len(prior)+1,
                 model=MODEL, voice=VOICE, requestSha256=sha(body), characters=c["characters"],
                 estimatedUsd=c["estimatedUsd"], retakeReason=retake, status="reserved")
        planned.append((r, body))
    return planned


def execute(r, body):
    # Reserve before a paid POST. Failed and interrupted attempts permanently count.
    target = TAKES / f"call-{r['call']:02}"
    target.mkdir(mode=0o700)
    save(target / "reservation.json", r)
    r["status"] = "failed"
    try:
        raw = exchange(body, read_key(), r)
        with (target / "source.wav").open("xb") as f:
            f.write(raw)
        r.update(inspect_source(target))
        r.update(estimatedUsd=estimate(r["characters"], r["seconds"]), status="decoded")
    except Exception as exc:
        r["errorType"] = type(exc).__name__
        sys.exit("Stopped. Review the call record before any further requests.")
    finally:
        save(target / "result.json", r)
        print(r["id"], r["call"], r["attempt"], r["status"], r.get("http_status"),
              r.get("seconds"), r.get("fullScaleSamples"), flush=True)


def main():
    p = argparse.ArgumentParser(allow_abbrev=False)
    p.add_argument("--go-api", nargs="+", choices=IDS)
    p.add_argument("--retake", metavar="REASON")
    a = p.parse_args()
    if not a.go_api:
        require(not a.retake, "Retake needs a chapter")
        return dry()
    require(not TAKES.is_symlink(), "Unsafe takes directory")
    TAKES.mkdir(exist_ok=True)
    with (TAKES / "reservation.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        jobs = plan(inputs()[2])
        require(jobs == load(ROOT / "plan.json")["chapters"], "Dry-run mismatch")
        for r, body in authorized_jobs(a.go_api, jobs, a.retake):
            execute(r, body)


if __name__ == "__main__":
    main()
