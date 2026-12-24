from __future__ import annotations


def perf_history(dev):
    try:
        lines = dev.PERF_LOG.read_text(encoding="utf-8").splitlines()
    except FileNotFoundError:
        return []
    rows = []
    for line in lines:
        try:
            row = dev.json.loads(line)
            if isinstance(row, dict):
                rows.append(row)
        except ValueError:
            pass  # Ignore torn lines without losing prior history.
    return rows


def perf_append(dev, record):
    # Owner-requested repo-local history: one append, no intermediate files.
    dev.PERF_LOG.parent.mkdir(parents=True, exist_ok=True)
    with dev.PERF_LOG.open("a", encoding="utf-8") as stream:
        stream.write(dev.json.dumps(record, ensure_ascii=True) + chr(10))


def perf_request(dev, endpoint, method, route, headers=None, body=None):
    conn = dev.http.client.HTTPConnection("127.0.0.1", int(endpoint["port"]), timeout=2)
    try:
        start = dev.time.monotonic()
        conn.request(method, route, body=body, headers=headers or {})
        response = conn.getresponse()
        first = response.read(1)
        ttfb = (dev.time.monotonic() - start) * 1000
        data = first + response.read()
        if response.status != 200:
            raise RuntimeError(f"{route}: HTTP {response.status}")
        return data.decode("utf-8", errors="replace"), ttfb
    finally:
        conn.close()


def perf_compare(record, prior):
    if prior is None:
        return None
    change = record["total_ops_s"] - prior["total_ops_s"]
    sites, old = record["sites_ops_s"], prior["sites_ops_s"]
    movers = sorted(({"site": k, "delta_ops_s": sites.get(k, 0) - old.get(k, 0)}
                     for k in sites.keys() | old.keys()),
                    key=lambda r: (-abs(r["delta_ops_s"]), r["site"]))[:5]
    return {"delta_ops_s": change,
            "percent": change / prior["total_ops_s"] * 100 if prior["total_ops_s"] else None,
            "heap_alloc_mb": record["heap_alloc_mb"] - prior["heap_alloc_mb"],
            "ttfb_ms": {k: record["ttfb_ms"][k] - prior["ttfb_ms"][k] for k in record["ttfb_ms"]},
            "max_site_increase_ops_s": max((sites.get(k, 0) - old.get(k, 0) for k in sites.keys() | old.keys()), default=0),
            "top_movers": movers}


def perf_references(rows, host, system):
    records = [r for r in rows if r.get("kind") == "reload" and
               (r.get("host"), r.get("os")) == (host, system)]
    completed = [r for r in records if not r["partial"]]
    pins = [r["record_id"] for r in rows if r.get("kind") == "baseline" and
            (r.get("host"), r.get("os")) == (host, system)]
    baseline = next((r for r in reversed(records) if pins and r["id"] == pins[-1]), None)
    return (completed or records or [None])[-1], baseline


def perf_urgency(record):
    d = record.get("previous_delta")
    if d and ((record["total_ops_s"] >= 2 * record["previous_ops_s"] and d["delta_ops_s"] >= 50)
              or d["max_site_increase_ops_s"] >= 50):
        return "alarm"
    return "normal"


def perf_log(dev, last=10):
    print("SHA          partial  I/O ops/s  Heap MB  TTFB ms  delta ops/s")
    for r in [r for r in dev.perf_history() if r.get("kind") == "reload"][-last:]:
        d = r.get("previous_delta")
        print(f"{r['sha'][:12]:12} {str(r['partial']):7} {r['total_ops_s']:9.2f} "
              f"{r['heap_alloc_mb']:8.2f} {r['ttfb_ms']['dashboard']:8.2f} "
              + (f"{d['delta_ops_s']:+.2f}" if d else "n/a"))
    return 0


def perf_baseline(dev, pin=None):
    rows = dev.perf_history()
    host, system = dev.platform.node(), dev.platform.system()
    if pin is not None:
        matches = [r for r in rows if r.get("kind") == "reload" and
                   (r.get("host"), r.get("os")) == (host, system) and r["sha"].startswith(pin)]
        if not matches:
            raise ValueError("no matching reload record on this host/OS")
        marker = {"kind": "baseline", "host": host, "os": system, "record_id": matches[-1]["id"]}
        dev.perf_append(marker)
        rows.append(marker)
    _, baseline = dev.perf_references(rows, host, system)
    print(dev.json.dumps(baseline, ensure_ascii=True) if baseline else "No pinned baseline")
    return 0


class PerfWatch:
    def __init__(self, launcher, expected, seconds, warmup):
        dev = self._dev
        self.endpoint = launcher.read_daemon_endpoint(launcher.proxy_daemon_dir(dict(dev.os.environ)))
        self.expected, self.start, self.failed = expected, None, False
        self.ready = dev.time.monotonic() + min(warmup, seconds / 2)
        self.rows = dev.perf_history()
        cookie, _ = dev.perf_request(self.endpoint, "POST", "/auth/cookie",
                                     {"Authorization": f"Bearer {self.endpoint['token']}"})
        cookie = dev.json.loads(cookie)
        if cookie.get("name") != "ws_dashboard_localhost" or not cookie.get("value"):
            raise ValueError("cookie exchange failed")
        self.headers = {"Cookie": f"ws_dashboard_localhost={cookie['value']}"}

    def snapshot(self):
        dev = self._dev
        streams, _ = dev.perf_request(self.endpoint, "GET", "/debug/pprof/streams", self.headers)
        counters = {k: float(v) for k, v in dev.json.loads(streams).items() if k.startswith("file_io_")}
        if "file_io_total" not in counters:
            raise ValueError("streams missing file_io_total")
        heap, _ = dev.perf_request(self.endpoint, "GET", "/debug/pprof/heap?debug=1", self.headers)
        memory = {}
        for name in ("HeapAlloc", "HeapInuse"):
            match = dev.re.search(r"^#?\s*" + name + r"\s*=\s*(\d+)", heap, dev.re.MULTILINE)
            if not match:
                raise ValueError(f"heap missing {name}")
            memory[name] = int(match[1]) / (1024 * 1024)
        ttfb = {name: dev.perf_request(self.endpoint, "GET", route, headers)[1]
                for name, route, headers in (("health", "/health", {}), ("dashboard", "/", self.headers))}
        return {"time": dev.time.monotonic(), "counters": counters, "memory": memory, "ttfb_ms": ttfb}

    def tick(self, end=False, early=False):
        dev = self._dev
        if self.failed:
            return
        try:
            if self.start is None:
                if dev.time.monotonic() >= self.ready:
                    self.start = self.snapshot()
                return
            if not end:
                return
            finish = self.snapshot()
            elapsed = finish["time"] - self.start["time"]
            if elapsed <= 0:
                raise ValueError("empty measurement window")
            rates = {k: (v - self.start["counters"].get(k, 0)) / elapsed
                     for k, v in finish["counters"].items()}
            if any(v < 0 for v in rates.values()):
                raise ValueError("counter reset during watch")
            sites = {}
            for key, value in rates.items():
                if key.startswith("file_io_site:"):
                    key = dev.re.sub(r":\d+(?=:[^:]+$)", "", key.removeprefix("file_io_site:"))
                    sites[key] = sites.get(key, 0) + value
            record = {"kind": "reload", "id": dev.uuid.uuid4().hex, "timestamp": dev.time.time(),
                      "host": dev.platform.node(), "os": dev.platform.system(),
                      "sha": self.expected.get("source_commit", self.expected.get("content_hash", "unknown")),
                      "duration_s": elapsed, "partial": early or elapsed < 120,
                      "total_ops_s": rates["file_io_total"], "sites_ops_s": sites,
                      "counters_ops_s": {k: v for k, v in rates.items() if not k.startswith("file_io_site:")},
                      "top_raw_sites": dict(sorted(((k, v) for k, v in rates.items() if k.startswith("file_io_site:")),
                                                   key=lambda pair: -pair[1])[:20]),
                      "heap_alloc_mb": finish["memory"]["HeapAlloc"],
                      "heap_inuse_mb": finish["memory"]["HeapInuse"], "ttfb_ms": finish["ttfb_ms"]}
            previous, baseline = dev.perf_references(self.rows, record["host"], record["os"])
            record["previous_ops_s"] = previous["total_ops_s"] if previous else None
            record["previous_delta"] = dev.perf_compare(record, previous)
            record["baseline_delta"] = dev.perf_compare(record, baseline)
            summary = {k: record[k] for k in ("sha", "duration_s", "partial", "total_ops_s",
                       "heap_alloc_mb", "heap_inuse_mb", "ttfb_ms", "previous_delta", "baseline_delta")}
            print("PERF_DELTA " + dev.json.dumps(summary, ensure_ascii=True, sort_keys=True))
            dev.perf_append(record)
            message = (f"리로드 성능: I/O {record['total_ops_s']:.2f} ops/s, "
                       f"HeapAlloc {record['heap_alloc_mb']:.2f} MB, "
                       f"TTFB {record['ttfb_ms']['dashboard']:.2f} ms; "
                       + dev.json.dumps(record['previous_delta'], ensure_ascii=False))
            dev.perf_request(self.endpoint, "POST", "/internal/user-alert",
                             {"Authorization": f"Bearer {self.endpoint['token']}", "Content-Type": "application/json"},
                             dev.json.dumps({"title": "리로드 성능 비교", "message": message,
                                             "urgency": dev.perf_urgency(record)}).encode("utf-8"))
        except Exception as exc:
            self.failed = True
            print(f"warning: perf watch unavailable ({exc})", file=dev.sys.stderr)
