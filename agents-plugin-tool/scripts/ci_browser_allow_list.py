#!/usr/bin/env python3
"""Check the browser-lane allow-list and print the entries of one package.

The whole file is checked on every run: line shape, selector, duplicates and the
ticket of each entry. Test names are checked for the selector being run only,
against the full lane inventory of its package. Every bad entry is reported on
stderr and nothing is printed; otherwise stdout has one `TestName ticket-stem`
line per entry of the selector.
"""
import argparse
from pathlib import Path
import re
import sys

SELECTORS = ('wsdashboard', 'wswhiteboard', 'ws-mcp', 'mcp', 'wsagent')
OPEN = ('idea', 'todo', 'ready')
CLOSED = (('.done', 'closed (in .done)'), ('.dropped', 'dropped (in .dropped)'))
NAME = re.compile(r'(Test|Example|Fuzz)\w*')
STEM = re.compile(r'[A-Za-z0-9][A-Za-z0-9._-]*')


def ticket_problem(tickets, stem):
    """None for exactly one open ticket file, else what is wrong with it."""
    found = [state for state in OPEN if (tickets / state / (stem + '.md')).is_file()]
    if len(found) == 1:
        return None
    if found:
        return 'has a file in more than one of ' + ', '.join(found)
    for state, label in CLOSED:
        if (tickets / state / (stem + '.md')).is_file():
            return 'is ' + label
    return 'does not exist'


def check(lines, tickets, selector, inventory):
    entries, errors, seen = [], [], {}
    for number, line in enumerate(lines, 1):
        text = line.strip()
        if not text or text.startswith('#'):
            continue

        def bad(message):
            errors.append('line %d: %s' % (number, message))

        fields = text.split()
        if len(fields) != 3 or not NAME.fullmatch(fields[1]) or not STEM.fullmatch(fields[2]):
            bad('malformed entry (want `<selector> <TestName> <ticket-stem>`): %s' % text)
            continue
        package, test, stem = fields
        if package not in SELECTORS:
            bad('unknown selector %s' % package)
            continue
        if (package, test) in seen:
            bad('duplicate of line %d: %s %s' % (seen[package, test], package, test))
            continue
        seen[package, test] = number
        problem = ticket_problem(tickets, stem)
        if problem:
            bad('%s %s: ticket %s %s' % (package, test, stem, problem))
        if package == selector:
            if test not in inventory:
                bad('%s is not in the %s browser-lane inventory' % (test, package))
            entries.append((test, stem))
    return entries, errors


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument('--list', required=True, type=Path)
    parser.add_argument('--tickets', required=True, type=Path)
    parser.add_argument('--selector', required=True, choices=SELECTORS)
    parser.add_argument('--inventory', required=True, type=Path,
                        help='the package\'s full lane test names, one per line')
    args = parser.parse_args()
    errors, entries = [], []
    if not args.tickets.is_dir():
        errors.append('ticket directory %s is missing' % args.tickets)
    if not args.list.is_file():
        errors.append('list file %s is missing' % args.list)
    if not errors:
        inventory = set(args.inventory.read_text(encoding='utf-8').split())
        try:
            lines = args.list.read_text(encoding='utf-8-sig').splitlines()
        except UnicodeDecodeError:
            errors.append('list file %s is not UTF-8' % args.list)
        else:
            entries, errors = check(lines, args.tickets, args.selector, inventory)
    for error in errors:
        print('[ci-test-shard] browser allow-list: ' + error, file=sys.stderr)
    if errors:
        return 1
    for test, stem in entries:
        print(test, stem)
    return 0


if __name__ == '__main__':
    sys.exit(main())
