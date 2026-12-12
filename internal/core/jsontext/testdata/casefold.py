"""Writes casefold_table.go: every character Python's str.casefold changes.

    <ldo-cli>/.venv/bin/python testdata/casefold.py > casefold_table.go

Go has no full case folding of its own, and Check must call two keys the same in all
but case exactly when the Python ldo does, so the table is Python's, from the Python the
Python ldo runs on. Run it again when that Python's Unicode version moves on.
"""
import sys
import unicodedata

def quoted(text):
    out = []
    for char in text:
        code = ord(char)
        if 0x20 <= code < 0x7f and char not in '"\\':
            out.append(char)
        elif code <= 0xffff:
            out.append(f"\\u{code:04x}")
        else:
            out.append(f"\\U{code:08x}")
    return '"' + "".join(out) + '"'

entries = []
for code in range(0x110000):
    if 0xd800 <= code <= 0xdfff:
        continue
    char = chr(code)
    folded = char.casefold()
    if folded != char:
        entries.append(f"{{0x{code:04x}, {quoted(folded)}}}")

lines = [
    f"// Code generated from str.casefold of Python {sys.version_info.major}.{sys.version_info.minor}"
    f" (Unicode {unicodedata.unidata_version}). DO NOT EDIT.",
    "",
    "package jsontext",
    "",
    "// folds is every character Python's str.casefold changes, in order, and what it",
    "// becomes.",
    "var folds = [...]fold{",
]
row = []
width = 0
for entry in entries:
    if row and width + len(entry) + 2 > 92:
        lines.append("\t" + " ".join(part + "," for part in row))
        row, width = [], 0
    row.append(entry)
    width += len(entry) + 2
if row:
    lines.append("\t" + " ".join(part + "," for part in row))
lines.append("}")
print("\n".join(lines))
