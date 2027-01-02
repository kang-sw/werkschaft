#!/usr/bin/env python3
"""Selective Go retries. Logs are blobs retained with the shard artifacts."""
import argparse
import json
import math
import os
from pathlib import Path
import re
import signal
import subprocess
import sys
import time


class Runner:
    def __init__(self, deadline):
        self.deadline = deadline
        self.child = None
        signal.signal(signal.SIGTERM, self.interrupt)
        signal.signal(signal.SIGINT, self.interrupt)

    def stop(self):
        if self.child is not None:
            if os.name == 'posix':
                try:
                    os.killpg(self.child.pid, signal.SIGKILL)
                except (ProcessLookupError, PermissionError):
                    # macOS answers EPERM when only zombies are left in the group.
                    pass
            elif self.child.poll() is None:
                subprocess.run(['taskkill', '/F', '/T', '/PID', str(self.child.pid)],
                               stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            self.child.wait()
            self.child = None

    def interrupt(self, signum, _frame):
        self.stop()
        raise SystemExit(128 + signum)

    def run(self, command, log, cwd=None, stdin=None):
        remaining = self.deadline - time.time()
        if remaining <= 0:
            log.write_text('RETRY DEADLINE EXCEEDED\n', encoding='utf-8')
            return 124
        env = dict(os.environ, WS_TEST_RETRY_ACTIVE='1')
        with log.open('w', encoding='utf-8') as output:
            self.child = subprocess.Popen(command, cwd=cwd, env=env, stdout=output,
                                          stderr=subprocess.STDOUT, stdin=stdin,
                                          start_new_session=(os.name == 'posix'))
            try:
                rc = self.child.wait(timeout=remaining)
            except subprocess.TimeoutExpired:
                self.stop()
                output.write('RETRY DEADLINE EXCEEDED\n')
                return 124
            finally:
                # Reap descendants retaining handles even after the command exits.
                self.stop()
        return rc


def events(raw, decoded):
    packages = {}
    with raw.open(encoding='utf-8', errors='replace') as source, decoded.open('w', encoding='utf-8') as output:
        for line in source:
            try:
                event = json.loads(line)
            except ValueError:
                output.write(line)
                # Build diagnostics may be outside the JSON stream.
                if 'DATA RACE' in line or '[build failed]' in line:
                    packages.setdefault('', {'tests': {}, 'bad': True})
                continue
            if not isinstance(event, dict):
                output.write(line)
                continue
            text = event.get('Output', '')
            output.write(text)
            pkg = event.get('Package', '')
            state = packages.setdefault(pkg, {'tests': {}, 'bad': False})
            if '[no tests to run]' in text or 'warning: no tests to run' in text:
                state['empty'] = True
            if 'DATA RACE' in text or '[build failed]' in text or event.get('Action') == 'build-fail':
                state['bad'] = True
            name = event.get('Test', '')
            action = event.get('Action')
            if name and '/' not in name and action in ('run', 'pass', 'fail', 'skip'):
                state['tests'][name] = action
            elif not name and action in ('pass', 'fail', 'skip'):
                state['result'] = action
    return packages


def strip_flags(args, names, binary=False):
    result = []
    index = 0
    prefix = '-test.' if binary else '-'
    while index < len(args):
        arg = args[index]
        name = arg.split('=', 1)[0]
        if name in [prefix + n for n in names]:
            if '=' not in arg and name not in (prefix + 'json', prefix + 'v'):
                index += 1
        else:
            result.append(arg)
        index += 1
    return result


def flag(args, name, default=''):
    value = default
    for index, arg in enumerate(args):
        if arg == name and index + 1 < len(args):
            value = args[index + 1]
        elif arg.startswith(name + '='):
            value = arg.split('=', 1)[1]
    return value


def selection_supported(args, binary):
    """Only recover selections whose top-level inventory is provable."""
    prefix = '-test.' if binary else '-'
    for arg in args:
        name = arg.split('=', 1)[0]
        # Go accepts aliases which strip_flags/flag intentionally do not parse.
        # Do not silently drop their operands or override them during retries.
        normalized = name.lstrip('-').removeprefix('test.')
        if normalized in ('run', 'skip', 'count', 'list'):
            if name != prefix + normalized:
                return False
    return True


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--mode', choices=('go', 'binary'), required=True)
    parser.add_argument('--log', type=Path, required=True)
    parser.add_argument('--deadline', type=float, required=True)
    parser.add_argument('--package')
    parser.add_argument('--cwd')
    parser.add_argument('command', nargs=argparse.REMAINDER)
    args = parser.parse_args()
    limit = os.environ.get('WS_TEST_MAX_RETRIES', '5')
    if not limit.isdigit() or not math.isfinite(args.deadline):
        parser.error('retry count must be nonnegative and deadline must be finite')
    limit = int(limit)
    if os.environ.get('WS_TEST_RETRY_ACTIVE'):
        limit = 0
    deadline = args.deadline
    supplied = os.environ.get('WS_TEST_RETRY_DEADLINE')
    if supplied:
        if not supplied.isdigit():
            parser.error('WS_TEST_RETRY_DEADLINE must be absolute Unix epoch seconds')
        deadline = min(deadline, int(supplied))
    runner = Runner(args.deadline)
    command = args.command[1:] if args.command[:1] == ['--'] else args.command
    binary = args.mode == 'binary'
    # Probes and benchmark/fuzz operations retain their original CLI behavior.
    non_test = {'-list', '-bench', '-fuzz', '-c', '-n', '-h', '-help',
                '--help', '-args', '-exec', '-test.list', '-test.bench',
                '-test.fuzz', '-test.help'}
    if limit == 0 or any(arg.split('=', 1)[0] in non_test for arg in command[1:]):
        return runner.run(command, args.log, args.cwd)
    caller_json = not binary and any(
        arg == '-json' or arg == '-json=true' for arg in command[2:])
    if binary:
        base = strip_flags(command[1:], ('run', 'count', 'list', 'v'), True)
        pattern = flag(command[1:], '-test.run', '.')
        initial = command + ['-test.v=test2json']
    else:
        # Packages are supplied explicitly by the shard runner. Remove only
        # those positional operands, leaving values of flags intact.
        values = {'-timeout', '-tags', '-run', '-skip', '-count', '-parallel', '-cpu',
                  '-shuffle', '-coverprofile', '-vet', '-p', '-list', '-bench',
                  '-benchtime', '-fuzz', '-fuzztime', '-fuzzminimizetime',
                  '-blockprofile', '-blockprofilerate', '-cpuprofile', '-memprofile',
                  '-memprofilerate', '-mutexprofile', '-mutexprofilefraction',
                  '-outputdir', '-trace', '-args', '-asmflags', '-buildmode',
                  '-compiler', '-gccgoflags', '-gcflags', '-ldflags', '-mod',
                  '-modfile', '-overlay', '-pkgdir', '-toolexec', '-coverpkg',
                  '-covermode', '-o', '-exec', '-buildvcs'}
        base = []
        take_value = False
        for arg in command[2:]:
            if take_value or arg.startswith('-'):
                base.append(arg)
            take_value = arg in values and '=' not in arg and not take_value
        pattern = flag(base, '-run', '.')
        base = strip_flags(base, ('run', 'count', 'list', 'json', 'v'))
        initial = command + ['-json']
    skip = flag(command[1:] if binary else command[2:],
                '-test.skip' if binary else '-skip')
    supported = selection_supported(command[1:] if binary else command[2:], binary)
    # testing.splitRegexp treats slash-separated subtest filters and rewrites
    # whitespace. -list uses a plain Go regexp instead. Until those selections
    # can be reproduced exactly, retain the original failure.
    supported = supported and not any(
        '/' in value or any(c.isspace() for c in value) for value in (pattern, skip))
    # GOFLAGS can carry selection aliases outside the explicit command.
    supported = supported and not any(
        token.split('=', 1)[0].lstrip('-').removeprefix('test.')
        in ('run', 'skip', 'count', 'list')
        for token in os.environ.get('GOFLAGS', '').split())
    raw = args.log.with_suffix('.events.log')
    started = time.monotonic()
    def execute(command, raw, decoded, cwd=None):
        if binary:
            text = raw.with_suffix('.binary.log')
            rc = runner.run(command, text, cwd)
            # test2json maps binary errors to exit 1. Convert captured output
            # through stdin instead, retaining the actual test binary status.
            with text.open('rb') as source:
                converted = runner.run(['go', 'tool', 'test2json', '-t', '-p', args.package], raw, stdin=source)
            if converted != 0:
                # Conversion shares the deadline, but must never hide the
                # binary's output when the budget expires before conversion.
                decoded.write_bytes(text.read_bytes())
                return 124 if 124 in (rc, converted) else (rc or converted), {}
        else:
            rc = runner.run(command, raw, cwd)
        states = events(raw, decoded)
        if caller_json and not binary:
            decoded.write_bytes(raw.read_bytes())
        if binary and rc != 0:
            states.setdefault(args.package, {'tests': {}, 'bad': False})['result'] = 'fail'
        return rc, states

    original_rc, states = execute(initial, raw, args.log, args.cwd)
    runner.deadline = deadline
    if original_rc == 0 or limit == 0 or original_rc == 124:
        return original_rc
    failed = {pkg: state for pkg, state in states.items() if state.get('result') == 'fail'}
    if not supported or not failed or any(s['bad'] for s in states.values()):
        return original_rc
    # An incomplete package stream cannot be explained by another package's
    # recoverable failure (e.g. a truncated stream after a process crash).
    unresolved = any(s.get('result') not in ('pass', 'fail', 'skip')
                     for s in states.values())
    summary = args.log.parent / 'retry-summary.log'

    def report(message):
        print(message, flush=True)
        with summary.open('a', encoding='utf-8') as output:
            output.write(message + '\n')

    def timeout_reason():
        if supplied and deadline < args.deadline and time.time() < args.deadline:
            return 'retry window expired'
        return 'shard deadline exceeded'

    for number, (pkg, state) in enumerate(sorted(failed.items()), 1):
        if not any(action in ('run', 'fail') for action in state['tests'].values()):
            # Never infer a test failure from TestMain rejecting before RUN or
            # after all observed tests passed/skipped.
            unresolved = True
            continue
        # Indexed shards already encode the complete selection in this regex.
        # Rediscovery can omit a never-started member and conceal lost coverage.
        exact_names = re.fullmatch(
            r'\^\(((?:Test|Example|Fuzz)\w*(?:\|(?:Test|Example|Fuzz)\w*)*)\)\$',
            pattern)
        def discover_names(expression, suffix):
            inventory = args.log.with_name(
                args.log.stem + '-inventory-%d%s.log' % (number, suffix))
            # testing.listTests ignores -run and -skip. Ask Go's regexp engine
            # directly for each set; never reinterpret RE2 with Python re.
            discovery_base = strip_flags(base, ('skip',), binary)
            if binary:
                discover = command[:1] + discovery_base + ['-test.list=' + expression]
            else:
                discover = command[:2] + discovery_base + ['-list=' + expression, pkg]
            inventory_rc = runner.run(discover, inventory, args.cwd)
            candidates = inventory.read_text(encoding='utf-8').splitlines()
            return inventory_rc, {line.strip() for line in candidates
                                  if re.fullmatch(r'(?:Test|Example|Fuzz)\w*', line.strip())}

        if exact_names:
            names = set(exact_names.group(1).split('|'))
        else:
            inventory_rc, names = discover_names(pattern or '.', '')
            if inventory_rc == 124:
                report('[ci-test-shard] %s during inventory %s elapsed=%.2fs' %
                       (timeout_reason(), pkg, time.monotonic() - started))
                return 124
            if inventory_rc != 0:
                unresolved = True
                continue
        if skip:
            inventory_rc, skipped = discover_names(skip, '-skip')
            if inventory_rc == 124:
                report('[ci-test-shard] %s during inventory %s elapsed=%.2fs' %
                       (timeout_reason(), pkg, time.monotonic() - started))
                return 124
            if inventory_rc != 0:
                unresolved = True
                continue
            names -= skipped
        targets = names - {name for name, action in state['tests'].items() if action in ('pass', 'skip')}
        if not names or not targets or not set(state['tests']).issubset(names):
            unresolved = True
            continue
        for test_number, name in enumerate(sorted(targets), 1):
            recovered = False
            for attempt in range(1, limit + 1):
                retry_log = args.log.with_name('%s-retry-%d-%d-%d.log' %
                                               (args.log.stem, number, test_number, attempt))
                exact = '^' + re.escape(name) + '$'
                if '/' in pattern:
                    exact += '/' + pattern.split('/', 1)[1]
                if binary:
                    retry = command[:1] + base + [
                        '-test.count=1', '-test.run=' + exact, '-test.v=test2json']
                else:
                    retry = command[:2] + base + ['-count=1', '-run=' + exact, '-json', pkg]
                report('[ci-test-shard] retry %s %s attempt=%d/%d' % (pkg, name, attempt, limit))
                retry_raw = retry_log.with_suffix('.events.log')
                rc, retried = execute(retry, retry_raw, retry_log, args.cwd)
                current = retried.get(pkg, {})
                if any(s['bad'] for s in retried.values()):
                    # Race/build failures taint the run, not just this target.
                    return rc or original_rc
                if (rc == 0 and not current.get('empty') and current.get('result') == 'pass'
                        and current.get('tests', {}).get(name) == 'pass'
                        and all(s.get('result') in ('pass', 'skip')
                                for s in retried.values())):
                    report('[ci-test-shard] recovered flake %s %s attempts=%d elapsed=%.2fs' %
                           (pkg, name, attempt + 1, time.monotonic() - started))
                    recovered = True
                    break
                if rc == 124:
                    report('[ci-test-shard] %s %s %s attempt=%d/%d elapsed=%.2fs' %
                           (timeout_reason(), pkg, name, attempt, limit, time.monotonic() - started))
                    return 124
                if rc != 0 and (
                        current.get('tests', {}).get(name) not in ('run', 'fail')
                        or current.get('result') != 'fail'
                        or any(other != pkg and s.get('result') != 'pass'
                               for other, s in retried.items())):
                    # No failed/unfinished target means this failure is
                    # independent; a later green attempt cannot clear it.
                    return rc
            if not recovered:
                report('[ci-test-shard] exhausted %s %s elapsed=%.2fs' %
                       (pkg, name, time.monotonic() - started))
                unresolved = True
    return original_rc if unresolved else 0


if __name__ == '__main__':
    sys.exit(main())
