#!/usr/bin/env python3
"""Count skipped browser-tagged tests in the logs one ci-test-shard.sh run wrote.

Prints one line for the shard runner to publish:

    total=N short=N playwright=N other=N[ partial=true]
    unknown (<reason>)

Each LOG is a text log. Its raw `<stem>.events.log` sibling, written when
retries are enabled, wins when it has per-test records: decoded text interleaves
packages, while events carry the exact package and test. Retry logs are never
passed, so only the initial attempt counts.
"""
import argparse
import bisect
import itertools
import json
import os
from pathlib import Path
import re
import sys
import threading

ROOT = Path(__file__).resolve().parents[1]

SITE = re.compile(r'^\s*((?:[A-Za-z]:)?[^\s:][^:]*_test\.go):(\d+):')
STATUS = re.compile(r'^=== (RUN|CONT|NAME|PAUSE)\s+(\S+)?')
RESULT = re.compile(r'^(.*?)--- (PASS|FAIL|SKIP): (\S+) \([\d.]+s\)$')
PACKAGE_END = re.compile(r'^(ok  |FAIL|\?   )\t(\S+)')
BUILD_FAILED = re.compile(r'\[(?:build|setup) failed\]')
# Framing bytes of `-test.v=test2json` output captured straight from a binary.
MARKERS = re.compile('[\x0e\x0f\x16]')
DEADLINE = 'RETRY DEADLINE EXCEEDED'
UNAVAILABLE = 'Playwright unavailable'
TIMEOUT_ENV = 'WS_SHARD_SKIP_REPORT_TIMEOUT_SEC'
DEFAULT_TIMEOUT = 30.0


class Test:
    def __init__(self):
        self.sites = []
        self.unavailable = False
        self.skipped = False

    def output(self, line):
        match = SITE.match(line)
        if match:
            self.sites.append((re.split(r'[\\/]', match.group(1))[-1], int(match.group(2))))
        if UNAVAILABLE in line:
            self.unavailable = True


class Package:
    """One package's stream. The binary prints PASS or FAIL alone only when
    every test had its turn; a panic, timeout or kill leaves no such line."""

    def __init__(self):
        self.tests = {}
        self.verdict = False
        self.result = None

    def finished(self):
        return self.verdict or self.result in ('pass', 'skip')


class Log:
    def __init__(self):
        self.records = False
        self.partial = False
        self.skips = []  # (package, test name, Test)

    def close(self, name, package):
        if package.tests and not package.finished():
            self.partial = True
        self.skips += [(name, test, state) for test, state in package.tests.items()
                       if state.skipped]


def event(line):
    if not line.startswith('{'):
        return None
    try:
        value = json.loads(line)
    except ValueError:
        return None
    return value if isinstance(value, dict) and 'Action' in value else None


def parse(path, package):
    """Read one log. The first event or test marker decides its format, so a
    test printing JSON inside a text log is not taken for an event."""
    log = Log()
    try:
        source = path.open(encoding='utf-8', errors='replace')
    except OSError:
        return log
    with source:
        lines = (line.rstrip('\r\n') for line in source)
        for line in lines:
            if event(line) is not None:
                parse_events(log, itertools.chain([line], lines))
                break
            if STATUS.match(MARKERS.sub('', line)):
                parse_text(log, itertools.chain([line], lines), package)
                break
            if BUILD_FAILED.search(line) or DEADLINE in line:
                log.partial = True
    return log


def parse_events(log, lines):
    packages = {}
    for line in lines:
        item = event(line)
        if item is None:
            if BUILD_FAILED.search(line) or line == DEADLINE:
                log.partial = True
            continue
        if 'Package' not in item:
            continue  # build-output and build-fail name an ImportPath
        package = packages.setdefault(item['Package'], Package())
        name, action = item.get('Test', ''), item['Action']
        text = MARKERS.sub('', item.get('Output', '')).rstrip('\r\n')
        if not name:
            if action in ('pass', 'fail', 'skip'):
                package.result = action
            elif text in ('PASS', 'FAIL'):
                package.verdict = True
            continue
        log.records = True
        if '/' in name:
            continue
        test = package.tests.setdefault(name, Test())
        if action == 'output':
            test.output(text)
        elif action == 'skip':
            test.skipped = True
    for name, package in packages.items():
        if not package.finished():
            log.partial = True
        log.close(name, package)
    # A complete stream without tests is a real zero.
    if packages and not log.partial:
        log.records = True


def parse_text(log, lines, only):
    package, current, seen = Package(), '', set()
    for line in lines:
        line = MARKERS.sub('', line)
        status = STATUS.match(line)
        if status:
            current = status.group(2) or ''
            if status.group(1) == 'RUN':
                log.records = True
                seen.add(current)
                if '/' not in current:
                    package.tests.setdefault(current, Test())
            elif status.group(1) == 'PAUSE':
                current = ''
            continue
        result = RESULT.match(line)
        if result and result.group(3) in seen:
            before, action, current = result.groups()
            # Indented results belong to subtests or to quoted output.
            if '/' not in current and not before[:1].isspace():
                package.tests[current].skipped = action == 'SKIP'
            continue
        if line in ('PASS', 'FAIL'):
            package.verdict = True
            continue
        end = PACKAGE_END.match(line)
        if end:
            package.result = 'fail' if end.group(1) == 'FAIL' else 'pass'
            if BUILD_FAILED.search(line):
                log.partial = True
            log.close(only or end.group(2), package)
            package, current, seen = Package(), '', set()
            continue
        if line == DEADLINE:
            log.partial = True
        if current in package.tests:
            package.tests[current].output(line)
    if only or package.finished():
        log.close(only, package)
    elif package.tests:
        log.partial = True  # killed before the line naming the package


TOKEN = re.compile(r'''(?P<skip>//[^\n]*|/\*.*?\*/|\s+)
    |(?P<text>"(?:\\.|[^"\\\n])*"|`[^`]*`|'(?:\\.|[^'\\\n])+')
    |(?P<word>[^\W\d]\w*)|(?P<number>\d[\w.]*)|(?P<op>.)''', re.X | re.S)
OPEN, CLOSE = '([{', ')]}'


class Source:
    """A Go file as tokens, without comments and with literals kept opaque."""

    def __init__(self, text):
        starts = [0] + [m.end() for m in re.finditer('\n', text)]
        self.tokens, self.lines, self.words = [], [], []
        for match in TOKEN.finditer(text):
            if match.lastgroup != 'skip':
                self.tokens.append(match.group() if match.lastgroup != 'text' else '""')
                self.lines.append(bisect.bisect_right(starts, match.start()))
                self.words.append(match.lastgroup == 'word')
        self.match, stack = {}, []
        for index, token in enumerate(self.tokens):
            if token in OPEN:
                stack.append(index)
            elif token in CLOSE and stack:
                self.match[stack.pop()] = index
        self.short_bodies = [body for index, token in enumerate(self.tokens)
                             if token == 'if' for body in self.short_body(index)]

    def short_body(self, index):
        """Yield the body span of an `if` whose condition calls testing.Short()."""
        start = index = index + 1
        nested = False  # the next brace opens a func, struct or interface
        while index < len(self.tokens):
            token = self.tokens[index]
            if token == '{' and not nested:
                call = ['testing', '.', 'Short', '(']
                if any(self.tokens[i:i + 4] == call for i in range(start, index)):
                    yield index, self.match.get(index, len(self.tokens))
                return
            if token in OPEN:
                nested = nested and token != '{'
                index = self.match.get(index, len(self.tokens))
            elif token in ('func', 'struct', 'interface'):
                nested = True
            elif token == ';':
                start = index + 1
            index += 1

    def skip_call(self, line):
        """Index of the last skip-like call on a line, or None."""
        found = None
        for index in range(*self.span(line)):
            if (self.words[index] and self.tokens[index + 1:index + 2] == ['(']
                    and re.search('skip|^require', self.tokens[index], re.I)):
                found = index
        return found

    def span(self, line):
        return bisect.bisect_left(self.lines, line), bisect.bisect_right(self.lines, line)

    def under_short(self, line):
        index = self.skip_call(line)
        if index is None:
            index, end = self.span(line)
            if index == end:
                return False
        return any(start < index < end for start, end in self.short_bodies)

    def declares(self, name):
        depth = 0
        for index, token in enumerate(self.tokens):
            if token in OPEN:
                depth += 1
            elif token in CLOSE:
                depth -= 1
            elif depth == 0 and token == 'func' and self.tokens[index + 1:index + 3] == [name, '(']:
                return True
        return False


def constraint(text):
    """The //go:build expression before the package clause, or ''."""
    for match in TOKEN.finditer(text):
        if match.lastgroup != 'skip':
            return ''
        if match.group().startswith('//go:build '):
            return match.group()[len('//go:build '):]
    return ''


def requires_browser(text):
    """Whether no build without the browser tag can include this file."""
    tokens = re.findall(r'&&|\|\||[!()]|[\w.]+', constraint(text).split('//')[0])
    if 'browser' not in tokens:
        return False
    tags = sorted({t for t in tokens if re.match(r'[\w.]', t)} - {'browser'})
    words = {'&&': ' and ', '||': ' or ', '!': ' not ', '(': '(', ')': ')'}
    # Only these operators and tag lookups reach eval.
    expression = ''.join(words.get(t) or 'tag[%r]' % t for t in tokens).strip()
    code = compile(expression, 'constraint', 'eval')
    return not any(
        eval(code, {'__builtins__': {}}, {'tag': dict(zip(tags, values), browser=False)})
        for values in itertools.product((False, True), repeat=len(tags)))


class Sources:
    def __init__(self, root):
        self.root = root
        module = re.search(r'^module\s+"?([^\s"]+)', read(root / 'go.mod'), re.M)
        self.module = module.group(1) if module else None
        self.texts, self.browsers, self.sources = {}, {}, {}
        self.declarations = {}  # directory -> name -> browser files declaring it

    def directory(self, package):
        if package == self.module:
            return self.root
        for prefix in ('./', (self.module or '.') + '/'):
            if package.startswith(prefix) and (self.root / package[len(prefix):]).is_dir():
                return self.root / package[len(prefix):]
        raise LookupError('unresolved package')

    def text(self, path):
        if path not in self.texts:
            self.texts[path] = read(path)
        return self.texts[path]

    def browser(self, path):
        if path not in self.browsers:
            self.browsers[path] = requires_browser(self.text(path))
        return self.browsers[path]

    def source(self, path):
        if path not in self.sources:
            self.sources[path] = Source(self.text(path))
        return self.sources[path]

    def declared_in_browser_file(self, directory, name):
        if directory not in self.declarations:
            names = self.declarations[directory] = {}
            for path in sorted(directory.glob('*_test.go')):
                if self.browser(path):
                    for match in re.finditer(r'^func\s+(\w+)\s*\(', self.text(path), re.M):
                        names.setdefault(match.group(1), []).append(path)
        # The pattern also matches inside raw strings and comments; confirm on tokens.
        return any(self.source(path).declares(name)
                   for path in self.declarations[directory].get(name, ()))

    def category(self, package, name, test, short):
        """playwright, short or other; None when it is not a browser test."""
        directory = self.directory(package)
        sites = [(directory / file, line) for file, line in test.sites
                 if (directory / file).is_file()]
        calls = [site for site in sites if self.source(site[0]).skip_call(site[1]) is not None]
        site = (calls or sites or [None])[-1]
        if not (site and self.browser(site[0])) and not self.declared_in_browser_file(directory, name):
            return None
        if test.unavailable:
            return 'playwright'
        if short and site and self.source(site[0]).under_short(site[1]):
            return 'short'
        return 'other'


def read(path):
    try:
        return path.read_text(encoding='utf-8', errors='replace')
    except OSError:
        return ''


def summarize(paths, package='', short=False, partial=False, root=ROOT):
    logs = []
    for path in paths:
        log = parse(path.with_suffix('.events.log'), package)
        logs.append(log if log.records else parse(path, package))
    if not any(log.records for log in logs):
        return 'unknown (no per-test records)'
    partial = partial or any(log.partial or not log.records for log in logs)
    sources, seen = Sources(root), set()
    counts = {'short': 0, 'playwright': 0, 'other': 0}
    for name, test, state in itertools.chain.from_iterable(log.skips for log in logs):
        try:
            key = (sources.directory(name), test)
            category = None if key in seen else sources.category(name, test, state, short)
        except LookupError as error:
            return 'unknown (%s)' % error
        seen.add(key)
        if category:
            counts[category] += 1
    return 'total=%d short=%d playwright=%d other=%d%s' % (
        sum(counts.values()), counts['short'], counts['playwright'], counts['other'],
        ' partial=true' if partial else '')


def time_limit(value):
    """Seconds the count may take; an unusable override means the default."""
    try:
        seconds = float(value)
    except (TypeError, ValueError):
        return DEFAULT_TIMEOUT
    return seconds if 0 < seconds <= threading.TIMEOUT_MAX else DEFAULT_TIMEOUT


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--package', default='', help='the only package in these logs')
    parser.add_argument('--short', action='store_true', help='the lane passed -short')
    parser.add_argument('--partial', action='store_true', help='the run stopped early')
    parser.add_argument('logs', nargs='+', type=Path)
    args = parser.parse_args()
    # A thread, not signal.alarm, which Windows lacks. Whoever takes the lock
    # first prints the only line.
    printing = threading.Lock()

    def expire():
        printing.acquire()
        print('unknown (skip counter timed out)', flush=True)
        os._exit(0)

    timer = threading.Timer(time_limit(os.environ.get(TIMEOUT_ENV)), expire)
    timer.daemon = True
    timer.start()
    line = summarize(args.logs, args.package, args.short, args.partial)
    printing.acquire()
    timer.cancel()
    print(line, flush=True)


if __name__ == '__main__':
    sys.exit(main())
