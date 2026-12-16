#!/usr/bin/env python3
"""Checks that every error code the API can answer has a Spanish text in web/js/error-texts.js.

A code with no text reaches the person in English (apiFetch falls back to the API's message), which
is only noticed in use. The codes are found as string literals in snake_case on the lines of the
backend's non-test Go files that mention WriteError or "code"; the few literals that are not codes
are in NOT_CODES. Run from anywhere: it finds the repository from its own location.
"""
import pathlib
import re
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent

# Literals that show up on those lines and are not error codes.
NOT_CODES = {
    'attribute_options',
    'code',
    'country_code',
    'error',
    'error_code',
    'postal_code',
    'q',
    'transaction_files',
    'unicode',
}

texts = (ROOT / 'web/js/error-texts.js').read_text()
known = set(re.findall(r"^\s*'?([a-z][a-z0-9_]*)'?:", texts, re.M))

missing = {}
for path in sorted((ROOT / 'backend').rglob('*.go')):
    if path.name.endswith('_test.go'):
        continue
    for number, line in enumerate(path.read_text().splitlines(), 1):
        if not re.search(r'WriteError|[cC]ode\b|code,', line):
            continue
        for literal in re.findall(r'"([a-z][a-z0-9]*(?:_[a-z0-9]+)*)"', line):
            if literal not in known and literal not in NOT_CODES:
                missing.setdefault(literal, f'{path.relative_to(ROOT)}:{number}')

if missing:
    print('Error codes with no Spanish text in web/js/error-texts.js:')
    for code, where in sorted(missing.items()):
        print(f'  {code}  ({where})')
    print('Add the text, or list the literal in NOT_CODES of this script if it is not a code.')
    sys.exit(1)
print(f'All the error codes have a text ({len(known)} texts).')
