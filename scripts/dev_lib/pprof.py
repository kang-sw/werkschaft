"""Read-only daemon profiles that never expose the login credential."""
from __future__ import annotations

COOKIE_NAME = "ws_dashboard_localhost"
SNAPSHOTS = ("heap", "allocs", "goroutine")
DEFAULT_SECONDS = 10
MAX_SECONDS = 30
MAX_BYTES = 256 * 1024 * 1024
# Budget beyond the CPU sampling time, for connecting and transferring.
TIMEOUT_SECONDS = 30


def localhost_cookie(dev, token, send):
    """Exchange the endpoint token for a Cookie header value.

    send(method, route, headers) performs the request and returns its body.
    """
    cookie = dev.json.loads(send("POST", "/auth/cookie", {"Authorization": f"Bearer {token}"}))
    if cookie.get("name") != COOKIE_NAME or not cookie.get("value"):
        raise ValueError(f"cookie exchange failed: daemon did not issue {COOKIE_NAME} cookie")
    return f"{COOKIE_NAME}={cookie['value']}"


def add_parser(sub) -> None:
    pprof = sub.add_parser("pprof", help="save a daemon profile (read-only)")
    profiles = pprof.add_subparsers(dest="profile", required=True)
    for name in SNAPSHOTS + ("profile",):
        parser = profiles.add_parser(name)
        parser.add_argument("--out", metavar="PATH", help="new file to write (default: in the temp directory)")
        if name == "profile":
            parser.add_argument("--seconds", type=int, default=DEFAULT_SECONDS,
                                choices=range(1, MAX_SECONDS + 1), metavar=f"1..{MAX_SECONDS}",
                                help=f"CPU sampling time (default: {DEFAULT_SECONDS})")


class _Failure(Exception):
    """A failure whose message is built only from text this module controls."""


def _request(dev, port, method, route, headers, timeout, limit):
    """Return (status, body); the body of a non-200 answer is never read."""
    conn = dev.http.client.HTTPConnection("127.0.0.1", port, timeout=timeout)
    try:
        deadline = dev.time.monotonic() + timeout
        conn.request(method, route, headers=headers)
        response = conn.getresponse()
        body = bytearray()
        if response.status != 200:
            return response.status, body
        while True:
            chunk = response.read1(64 * 1024)
            if not chunk:
                break
            body += chunk
            if len(body) > limit:
                raise _Failure(f"response exceeds {limit} bytes")
            if dev.time.monotonic() > deadline:
                raise _Failure(f"response took longer than {timeout} seconds")
        if response.length:
            raise _Failure("response was cut short")
        return response.status, body
    finally:
        conn.close()


def _exchange(dev, endpoint, profile, seconds):
    port, token = int(endpoint["port"]), endpoint["token"]
    timeout = TIMEOUT_SECONDS + (seconds or 0)

    def get(route, headers):
        return _request(dev, port, "GET", route, headers, timeout, MAX_BYTES)

    def login(method, route, headers):
        status, body = _request(dev, port, method, route, headers, TIMEOUT_SECONDS, 64 * 1024)
        if status == 401:
            raise _Failure("the login was refused (HTTP 401)")
        if status != 200:
            raise _Failure(f"login failed: HTTP {status}")
        return body

    status, body = get("/health", {})
    if status != 200:
        raise _Failure(f"daemon health is unavailable: HTTP {status}")
    health = dev.json.loads(body)
    cookie = dev.localhost_cookie(token, login)
    route = f"/debug/pprof/{profile}"
    if profile == "profile":
        route += f"?seconds={seconds}"
    status, body = get(route, {"Cookie": cookie})
    if status == 401:
        raise _Failure("the login was refused (HTTP 401)")
    if status == 404:
        raise _Failure("profiling is off: WS_MCP_DASHBOARD_PPROF is not set on the daemon (HTTP 404)")
    if status != 200:
        raise _Failure(f"profile request failed: HTTP {status}")
    if token.encode() in body or cookie.partition("=")[2].encode() in body:
        raise _Failure("response contains the login credential; nothing written")
    return body, health, status


def fetch(dev, profile, seconds):
    """Return (body, health, status). No exception raised here carries a credential."""
    launcher = dev.load_launcher()
    endpoint = launcher.read_daemon_endpoint(launcher.proxy_daemon_dir(dict(dev.os.environ)))
    if endpoint is None:
        raise RuntimeError("no running daemon endpoint")
    try:
        return _exchange(dev, endpoint, profile, seconds)
    except _Failure as exc:
        failure = str(exc)
    except Exception as exc:
        # Library messages can quote header values, so keep only the type.
        failure = f"pprof request failed ({type(exc).__name__})"
    # Raised outside the handlers so the original is not chained to it.
    raise RuntimeError(failure)


def _write_new(dev, path, body) -> None:
    flags = dev.os.O_WRONLY | dev.os.O_CREAT | dev.os.O_EXCL | getattr(dev.os, "O_BINARY", 0)
    fd = dev.os.open(path, flags, 0o600)
    try:
        with dev.os.fdopen(fd, "wb") as stream:
            if hasattr(dev.os, "fchmod"):
                dev.os.fchmod(stream.fileno(), 0o600)
            stream.write(body)
    except BaseException:
        dev.os.unlink(path)
        raise


def run(dev, args) -> int:
    out = None if args.out is None else dev.Path(args.out).absolute()
    # Refuse before sampling; the exclusive open below still decides.
    if out is not None and dev.os.path.lexists(out):
        raise RuntimeError(f"output file already exists: {out}")
    body, health, status = fetch(dev, args.profile, getattr(args, "seconds", None))

    def label(key):
        value = str(health.get(key, ""))
        return value if dev.re.fullmatch(r"[0-9A-Za-z.+_-]{1,128}", value) else "unknown"

    pid = label("pid")
    if out is None:
        now = dev.time.time()
        stamp = dev.time.strftime("%Y%m%dT%H%M%S", dev.time.gmtime(now))
        name = f"ws-pprof-{args.profile}-{pid}-{stamp}.{int(now % 1 * 1e6):06d}Z.pb.gz"
        out = dev.Path(dev.tempfile.gettempdir()) / name
    _write_new(dev, out, body)
    print(f"path={out} bytes={len(body)} pid={pid} version={label('version')} "
          f"content_hash={label('content_hash')} status={status}")
    return 0
