"""Writes python.json: what the Python ldo's core.json_schema gives for many patterns,
schemas and documents.

    <ldo-cli>/.venv/bin/python testdata/python.py > testdata/python.json

python_test.go reads the file and holds this package to it. The patterns and schemas are
the hand-picked ones below and generated ones, which a seed keeps the same from run to run.

    python.py --seed 7 --patterns 20000 --schemas 3000 > /tmp/more.json

writes generated ones alone, for a longer comparison: point JSONSCHEMA_PYTHON_CASES at the
file and run the package's tests (for minutes: among them are patterns with large counts
that neither Python's re nor Go's regexp is quick with). And

    python.py --real schema.json,document.yaml,more.json ... --broken 100 > /tmp/real.json

writes each schema given with each document after it (YAML or JSON, with --definition the
workflow definition inside a Logic App's file), and each document broken at random.

"texts" is the texts every pattern is searched in. Each of "patterns" is a pattern, what
Python's re made of it as json_schema reads one ("ok", "refused", or "crash" for an
exception json_schema does not catch), its own "texts" after the shared ones, and
"matches": a 1 or a 0 for each text, or a ? where Python was still searching after half a
second. A pattern with "piece" and "times" is searched in more texts after those, the
piece taken each of those times over. "needs" names what the pattern uses that Go's regexp cannot do, so that this
package refuses it where Python does not: "backref", "conditional", "possessive",
"atomic", "named" (\\N{...}), "unicode" ((?u:...)), "dollar" (a $ Python reads as its own),
"size" (repeats that multiply out to over a million) and "deep" (groups more than three
hundred deep).

Each of "schemas" is a schema as JSON text and its name, "refused" and "hint" where the
Python refuses it, else "documents" (each JSON text) and "results": for each document every
problem as [path, key, severity, rule, message]. Where this package is to differ, "here"
holds what it gives in place of that ("refused" and "hint"): a schema with a pattern Go's
regexp cannot do, or one the Python fails on, is refused.

"unquote" is texts and what urllib.parse.unquote makes of each, and "names" texts and
whether each is a name a group may have (str.isidentifier).
"""

import argparse
import copy
import json
import random
import re
import re._parser as sre_parser
import signal
import sys
import unicodedata
import warnings
from re._constants import (
    ASSERT,
    ASSERT_NOT,
    AT,
    AT_END,
    ATOMIC_GROUP,
    BRANCH,
    FAILURE,
    GROUPREF,
    GROUPREF_EXISTS,
    MAX_REPEAT,
    MAXREPEAT,
    MIN_REPEAT,
    POSSESSIVE_REPEAT,
    SUBPATTERN,
)
from urllib.parse import unquote

from libre_devops_helpers.core import json_schema, json_text, yaml_reader
from libre_devops_helpers.core.errors import InputError

warnings.simplefilter("ignore")

# Patterns: what Python did ------------------------------------------------------------------

MOST_COST = 1_000_000
MOST_NESTING = 300
FAILS = (OverflowError, ValueError, RecursionError, MemoryError)

FIXED_TEXTS = [
    "", "a", "A", "b", "ab", "aB", "abc", "a\n", "\n", "\n\n", "a\nb", "abc123", " ", "\t", "\v", "\f", "\r",
    "\x1c", "\x85", "\xa0", "é", "É", "\u212a", "\u017f", "k", "K", "s", "S", "a$", "$", "_", "-", "a b", "aaaa",
    "aaaaaaaaaaaa", "0", "9", "42", "\u0663", "x" * 30, "\U0001f600", "a\U0001f600b", "{", "}", "{}", "a{2}", "[",
    "]", "^", "\\", "/", ".", "a.b", "foo", "foobar", "bar", "Foo", "FOO", "ab\n", "\nab", "ab\ncd", "aa", "bb",
    "[[token]]", "[[token", "token]]", "a[[b]]c", "[token]", "add-in.xll", "add in.xll", "aab", "abab", "ba", "1a", "a1", "a-b", "T1234", "T1234.001", "\x00", "\x07", "\x08", "ÿ", "\u0149", "ß", "z",
    "Z", "é\n", "a\r\n", "x", "xx", "xxx", "xxxx", "ab12", "#", " a ", "a#b", "a b c", "e\u0301", "aé", "éa",
]  # fmt: skip


class Timeout(Exception):
    pass


def _alarm(_signum, _frame):
    raise Timeout


signal.signal(signal.SIGALRM, _alarm)


def needs(python):
    """What a pattern Python reads uses that Go's regexp cannot do."""
    found = set()
    named = []
    lookup = unicodedata.lookup

    def noting(name):
        named.append(name)
        return lookup(name)

    parse_sub = sre_parser._parse_sub
    deepest = 0

    def measuring(source, state, verbose, nested):
        nonlocal deepest
        deepest = max(deepest, nested)
        return parse_sub(source, state, verbose, nested)

    unicodedata.lookup = noting
    sre_parser._parse_sub = measuring
    try:
        parsed = sre_parser.parse(python, re.ASCII)
    finally:
        unicodedata.lookup = lookup
        sre_parser._parse_sub = parse_sub
    if named:
        found.add("named")
    if deepest > 2 * MOST_NESTING:  # Python counts two for a group: its choices, then a sequence
        found.add("deep")
    types = re.ASCII | re.UNICODE | re.LOCALE

    def cost(sub, flags):
        """About how many characters ``sub`` matches, its repeats written out: as this
        package counts it, to refuse what multiplies out to more than a million."""
        total = 0
        for op, av in sub:
            if op in (ASSERT, ASSERT_NOT):
                total += max(1, cost(av[1], flags))
            elif op is FAILURE:  # (?!), which nothing passes
                total += 1
            elif op is GROUPREF:
                found.add("backref")
            elif op is GROUPREF_EXISTS:
                found.add("conditional")
                total += cost(av[1], flags) + (cost(av[2], flags) if av[2] is not None else 0)
            elif op is ATOMIC_GROUP:
                found.add("atomic")
                total += cost(av, flags)
            elif op is SUBPATTERN:
                _group, add, remove, inside = av
                if add & re.UNICODE:
                    found.add("unicode")
                inner = flags & ~types if add & types else flags
                total += max(1, cost(inside, (inner | add) & ~remove))
            elif op in (MAX_REPEAT, MIN_REPEAT, POSSESSIVE_REPEAT):
                if op is POSSESSIVE_REPEAT:
                    found.add("possessive")
                least, most, inside = av
                each = cost(inside, flags)
                longest = least + 1 if most == MAXREPEAT else most
                if most and each * longest > MOST_COST:
                    found.add("size")
                total += min(each * longest, MOST_COST) if most else 1
            elif op is BRANCH:
                total += sum(cost(branch, flags) for branch in av[1])
            else:
                if op is AT and av is AT_END and not flags & re.MULTILINE:
                    found.add("dollar")
                total += 1
        return total

    limit = sys.getrecursionlimit()
    sys.setrecursionlimit(50 * limit)  # for the deepest pattern re itself reads
    try:
        if cost(parsed, parsed.state.flags) > MOST_COST:
            found.add("size")
    finally:
        sys.setrecursionlimit(limit)
    return sorted(found)


def compiled(pattern):
    """A pattern as json_schema reads one: ("ok", the pattern), ("refused", why) or
    ("crash", the exception's name)."""
    try:
        return "ok", re.compile(json_schema._python_pattern(pattern), re.ASCII)
    except re.error as exc:
        return "refused", str(exc)
    except FAILS as exc:
        return "crash", type(exc).__name__


def pattern_case(pattern, own, piece="", times=()):
    outcome, read = compiled(pattern)
    case = {"pattern": pattern, "python": outcome}
    if outcome != "ok":
        return case
    case["needs"] = needs(json_schema._python_pattern(pattern))
    if times:
        case["piece"], case["times"] = piece, list(times)
    matches = []
    for text in FIXED_TEXTS + own + [piece * count for count in times]:
        signal.setitimer(signal.ITIMER_REAL, 0.5)
        try:
            matches.append("1" if read.search(text) is not None else "0")
        except Timeout:
            matches.append("?")
        finally:
            signal.setitimer(signal.ITIMER_REAL, 0)
    case["texts"] = own
    case["matches"] = "".join(matches)
    return case


# Patterns: which ---------------------------------------------------------------------------

HAND_PATTERNS = [
    r"^a\$$", "^[$]$", "^a$", "(?<=a)b", "(?<!a)b", r"\bé", "[^a]$", "(^[0-9]+\\.[0-9]+\\.[0-9]+\\.[0-9]+$)", "(unclosed",
    "@", "^(?<year>[0-9]{4})-[0-9]{2}$", "^PT[0-9]+[HM]$", r"^T\d{4}(\.\d{3})?$", "^[$a-z]+$", "^[^\\r\\n]*$", r"^\w+$",
    r"\B", r"a|\B", r"\Ba\B", r"^\B$", r"\b", r"(\B)*", r"x*\B", "[]$]", "[^]$]", "[]", "[^]", "[]a]", "[^]a]", "[a", "a]",
    "a{", "a{}", "a{1", "a{1,", "a{1,2", "a{,}", "a{,3}", "^a{,3}$", "x{2}{3}", "x**", "x+*", "x?*", "x*?", "x+?", "x??",
    "x{2}?", "x*+", "x++", "x?+", "x{2}+", "x*??", "x*?+", "^*", "$*", r"\b+", r"\A?", "(?:^)*", "(^)*", "()", "()*",
    "(|a)+b", "(a|)+b", "(a*)*", "(a*)+b", "(?:a*)*b", "a||b", "|", "", "a|", "|a", "(|)", "(?:)", "(?:)*", "(?i)", "(?i)a",
    "(?i)[a-c]", "(?i)[^a]", "(?i)[^A-Z]", "(?i)[Z-a]", "(?i)k", "(?i)\u212a", "(?i)é", "(?i)[é]",
    "(?i)[\\u0100-\\U00010000]", "(?i)[\\U00010400-\\U00010427]", "(?i)\\x41", "(?i)\\101", "(?i:a)b", "(?i:a)B", "a(?i:b)",
    "(?i)a(?-i:b)c", "(?-i:a)", "(?s).", ".", "(?s:.)a.", "(?m)^a$", "(?m)^b", "(?m)a$", "(?m)^$", "(?m:^)a", "^a(?m:^)b",
    "(?x) a b # c", "(?x)a\\ b", "(?x)[ ]", "(?x)a #[\n$", "(?x:a b)c d", "(?-x:a b)", "(?x)(?-x: a)", "a(?i)b", "(?i)(?m)a",
    "(?im)a", "(?mi)^A$", "(?a)\\w", "(?u)\\w", "(?u:\\w)", "(?L)a", "(?L:a)", "(?au)", "(?a:(?u:a))", "(?i-i:a)", "(?-a:a)",
    "(?i-u:a)", "(?z)", "(?#comment)a", "(?#comment", "a(?#x)*", "(?#[)$", "(?m)(?#[)$", "(?#[)$\\n", "\\N{BULLET}",
    "\\N{EM DASH}", "\\N", "[\\N{BULLET}]", "(?x)a # \\N{BULLET}\nb", "\\1", "()\\1", "(a)\\1", "(a)\\2", "\\0", "\\00",
    "\\000", "\\0000", "\\08", "\\18", "\\81", "\\101", "\\377", "\\400", "\\777", "[\\0]", "[\\101]", "[\\400]", "[\\8]",
    "[\\1]", "[\\18]", "\\x4", "\\x41", "\\x4g", "[\\x4]", "\\u00e9", "\\u00e", "\\U0001F600", "\\U0010FFFF", "\\U00110000",
    "\\U0001F60", "\\ud800", "[\\ud800-\\udfff]", "\\p{L}", "\\P{L}", "[\\p{L}]", "[\\P{L}]", "^[\\p{L}][\\p{L}0-9._]*$",
    "\\p{Lu}", "^\\P{Lu}+$", "\\p{Nd}", "\\p{C}", "\\p{Cc}", "\\p{Cn}", "\\p{Cs}", "\\p{Co}", "\\p{Zs}", "\\p{Sc}", "\\p{P}",
    "\\p{M}", "(?i)\\p{Lu}", "(?i)[\\p{Lu}]", "[^\\p{L}\\p{N}]", "[a-\\p{L}]", "[\\p{L}-z]", "[\\p{L}-]", "\\p{L}{2}", "\\p{LC}",
    "\\p{Lq}", "\\p{Q}", "\\p{l}", "\\p{}", "\\p{Lu1}", "\\p{L", "\\p{Letter}", "\\p{^L}", "\\pL", "\\\\p{L}", "[]\\P{L}]",
    "\\z", "\\Z", "\\A", "a\\Z", "\\Aa",
    "[\\A]", "[\\Z]", "[\\b]", "[\\B]", "\\k<n>", "(?<n>a)\\k<n>", "(?P<n>a)(?P=n)", "(?P=n)", "(?P<n>a)(?P<n>b)",
    "(?<n>a)(?<n>b)", "(?<n>a)|(?<m>b)", "(?<1>a)", "(?<é>a)", "(?<a-b>a)", "(?<>a)", "(?<", "(?<a", "(?P<a", "(?P", "(?",
    "(", ")", "a)", "(a", "((a)", "(a))", "(?P>a)", "(?Px)", "(?=a)", "(?!a)", "(?=)", "(?!)", "(?<=)", "(?<!)", "a(?=b)",
    "^(?!.*--)[a-z-]+$", "(?<=a)b", "(?<!a)b", "(?<=a|b)c", "(?<=a|bc)d", "(?<=a*)b", "(?<=a{2})b", "(?<=a{1,2})b", "(?<=^)a",
    "(?<=\\b)a", "(?<=ab)$", "(?<!\\n)$", "(?<=.)", "(?<=(?=a).)", "(?<=(?<=a)b)c", "(?=(?!b).)", "(?!(?=b))", "(?=a)*b", "(?=a)+",
    "(?!a){3}b", "(?:(?=a)|b)+", "(?:a(?=b)|b(?!b))*$", "(?=a|b)[^b]", "(?!)|a", "(?=^a)", "a(?=\\n)", "(?=.*b)a", "^(?=.*[0-9])(?=.*[a-z]).+$",
    "(?i)(?=A)a", "(?i)(?<=A)B", "(?s)(?=.\\n)a", "(?x)(?= a )a", "(?=\\B)", "(?!\\B)", "(?<=\\B)a", "^(?!\\B)$", "(?=(?i)a)", "(?=a", "(?!a",
    "(?<=a", "(?<", "(?<=", "(?<a>(?=a))", "(?=a)?b", "(?=a)??b", "(?=a)*+b", "(?:(?=a)a){2}", "(?:(?=.)[ab]){1001}", "(?=x{1000001})",
    "(?=(a)\\1)", "(?<=(?>a))b", "((?=a)|(?=b))c?", "(?!(.*?\\[\\[.*?|.*?\\]\\].*?)).*$", "^(?!\\[\\[)(.*?)(?<!\\]\\])$",
    "^(?!\\[\\[)((.|\\n|\\r)*?)(?<!\\]\\])$", "^(\\[\\[)[a-zA-Z_][a-zA-Z0-9_]*(\\]\\])$|^(?!(.*?\\[\\[.*?|.*?\\]\\].*?)).*$",
    "^(?!.*[\\r\\n\\f\\b\\v\\u0007\\t])[\\S]*\\.xll$", "(?>a)", "(?>a|ab)c", "(?(1)a|b)", "(a)?(?(1)b|c)", "[[:alpha:]]", "[[:alpha:]]+", "[[:^alpha:]]",
    "[a-z&&[^b]]", "[a--b]", "[a||b]", "[a~~b]", "[[a]]", "[\\d-z]", "[a-\\d]", "[\\d-]", "[-\\d]", "[z-a]", "[a-a]", "[a-]",
    "[-a]", "[-]", "[--]", "[---]", "[a-z-9]", "[]-a]", "[^-a]", "[^^]", "[\\^]", "[a^]", "[.]", "[$]", "[\\$]",
    "[*+?{}()|]", "[\\w-]", "[\\s\\S]", "[^\\s\\S]", "[\\S]", "[^\\S]", "\\S", "\\s", "[\\s]", "[^\\s]", "[\\W]", "[^\\W]",
    "[\\D]", "[^\\D]", "[^\\d\\s]", "[\\w\\s]", "\\S+", "^\\s*$", "^\\S*$", "a\\sb", "a[\\s]b", "a.b", "a\\.b", "a\\/b",
    "a/b", "\\-", "\\_", "\\ ", "\\é", "\\\n", "\\", "a\\", "\\\\", "\\\\\\", "\\a", "\\f", "\\v", "\\e", "\\cA", "\\h",
    "\\G", "\\Q", "\\R", "\\X", "\\K", "x{1001}", "^x{1001}$", "^x{1,1001}$", "^x{0,2000}$", "^(?:ab){1500}$",
    "^(?:x{50}){50}$", "^(?:x{1,63}\\.){1,127}$", "^(?:(?:x{10}){10}){10}$", "^(?:(?:x{10}){10}){11}$", "^x{999}$",
    "^x{1000}$", "^x{1000,}$", "^x{1001,}$", "^x{30}$", "^x{29}$", "^x{31}$", "^x{28,29}$", "^x{31,}$", "^x{,29}$",
    "^x{,30}$", "^x{30,}$", "x{4294967295}", "x{4294967294}", "x{99999999999999999999}", "x{3000000}", "^(?:x{3000}){3000}$",
    "x{1000001}", "(?:x{1000001}){0}", "(?:(?#[)$){0}", "x{600000}y{600000}", "^(?:x{100}){100}$",
    "x{0}", "^x{0}$", "x{0,0}", "(?:x{0})*", "^(?:x{0}y)*$", "x{1}*", "x{1}{1}", "x{1,1}+", "^.{0,65535}$",
    "^[a-z]{1,100000}x$", "(a|b|c|d)", "a|b|c", "ab|cd|ef", "^(?:a|b)*$", "^(?:a|ab)(?:c|bcd)$", "(?:a|b){2}c", "^(a|ab)+$",
    "a{2,3}?", "(a{2}){3}", "((a))", "(((((a)))))", "^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$", "^[A-Za-z_][A-Za-z0-9_]*$",
    "^[a-z][a-z0-9-]*$", "^\\d+$", "^[0-9]{4}-[0-9]{2}-[0-9]{2}$", "^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\\.)+[a-z]{2,}$",
    "^https?://[^\\s/$.?#].[^\\s]*$", "^[\\w.+-]+@[\\w-]+\\.[\\w.-]+$", "^\\+?[1-9]\\d{1,14}$", "^#(?:[0-9a-fA-F]{3}){1,2}$",
    "^(?:25[0-5]|2[0-4]\\d|1?\\d?\\d)(?:\\.(?:25[0-5]|2[0-4]\\d|1?\\d?\\d)){3}$", "^[\\u0000-\\uFFFF]*$", "^[^\\x00-\\x1F]+$",
    "^[\\x20-\\x7E]*$", "^\\p{L}+$", "^[a-zA-Z\\s]*$", "^.*$", "^.+$", "^$", "^\\s*$", "a$b", "a\\$b", "$a", "$$", "a$|b",
    "(a$)", "(?:a$)+", "[a$]", "a$$", "^^a", "a^b", "(?m)a^b", "\\Ab", "a\\Ab", "\\Z\\Z", "{", "}", "{}", "{1}", "a{1}b",
    "{,}", "{a,b}", "a{b}", "a{1,b}", "a{1}{", "a{ 1}", "]", "a]b", "a}b", "a{2,3}{", "*", "+", "?", "a|*", "(*)", "(?:*)",
    "a(?:)*", "a()*", "é+", "é{2}", "\U0001f600+", "^\U0001f600$", "^.$", "^..$", "^[^a]$", "^\\W$", "^\\D$", "\\w\\b\\W",
    "\\b\\w+\\b", "\\B\\w", "a\\b", "\\ba", "é\\b", "\\bé", "\\Bé", "é\\B", "a\\Bé", "^\\b", "\\b$", "^\\B", "\\B$",
    "(?i)\\bK\\b", "(?i)[k-s]", "(?i)[K-S]", "(?i)[A-z]", "(?i)[^k]", "(?i)[^\\W]", "(?i)[\\d-]", "(?i)\u017f", "(?i)S",
    "(?i)ß", "(?i)SS", "(?s)a.b", "(?s)^.*$", "(?s:a.b)", "(?-s:a.b)", "(?s)(?-s:.)", "(?m)(?-m:^a)", "(?m)\\Aa", "(?m)a\\Z",
    "(?x)a{2, 3}", "(?x)a {2}", "(?x)a{2} ?", "(?x)a* ?", "(?x)a *", "(?x)( ?:a)", "(?x)(? :a)", "(?x)[a b]", "(?x)\\ ",
    "(?x)a#b\nc", "(?x)#", "(?x)", "(?x) ", "(?x)\\#", "(?x)[#]", "(?x: a # b\n c)", "(?x:a)(?-x: b)", "(?i:(?x: a b))",
    "(?P<n>a)", "(?P<n1>a)(?P<n2>b)", "(?P<_>a)", "(?P<1n>a)", "(?P<n-1>a)", "(?P<n.1>a)", "(?P<n\u00ba>a)",
    "(?P<\u00aab>a)", "(?P<a\u0300>a)", "(?P<\u0300a>a)", "(?P<\u2118>a)", "(?P<a\u00b7>a)", "(?P<\u00b7a>a)",
    "(?P<\u037a>a)", "(?P<a\u037a>a)", "(?P<\u0e33>a)", "(?P<a\u0e33>a)", "(?P<\u309b>a)", "(?P<\U0001d7ce>a)",
    "(?P<a\U0001d7ce>a)", "(?P<\u4e00>a)", "(?P<a\u203f>a)", "(?P<\u203f>a)", "(?P<n >a)", "(?P<n\\>a)",
    "(" * 60 + "a" + ")" * 60, "(?:" * 300 + "a" + ")" * 300, "(" * 1200 + "a" + ")" * 1200,
    "(?i", "(?i-", "(?i-s", "(?-", "(?-i", "(?ia", "(?ia)", "(?ai-", "(?i-a:x)", "(?i-:x)", "(?-:x)", "(?i-i:x)", "(?i-sx",
    "(?is-x:", "(?iz)", "(?i-z:x)", "(?i-s)", "(?i-sz:x)", "(?-i)", "(?s-i:A.)", "(?i:)", "(?-i:)", "[a-", "[a", "[^", "[",
    "[\\d-", "[a-\\", "^x{2000}$", "^x{1000,2000}$", "^x{2000,}$", "^x{1999,2001}$", "^(?:xy){1000,}$", "x{" + "9" * 5000 + "}",
    "x{1," + "9" * 5000 + "}", "x{" + "0" * 5000 + "1}", "(?:||){100000}", "(?:a?){20000}", "(?:" * 301 + "a" + ")" * 301,
    "(?:a|b" * 300 + "c" + ")*" * 300, "x|y" + "(?:a|b" * 300 + "c" + ")*" * 300, "(?:a|b" * 301 + "c" + ")*" * 301,
    "(?:a|b" * 20 + "c" + "){1,2}" * 20, "(?:a|b" * 12 + "c" + "){1,2}" * 12,
]  # fmt: skip

LITERALS = list("abAB01 _-.,:;/#@!&~=<>'\"%") + ["é", "É", "ß", "k", "K", "\u212a", "\u017f", "\U0001f600", "\n", "\t", "x", "T"]
GOOD_ESCAPES = [
    r"\d", r"\D", r"\w", r"\W", r"\s", r"\S", r"\b", r"\B", r"\A", r"\Z", r"\n", r"\t", r"\v", r"\f", r"\r", r"\a",
    r"\\", r"\.", r"\/", r"\-", r"\$", r"\^", r"\[", r"\]", r"\(", r"\)", r"\{", r"\}", r"\|", r"\*", r"\+", r"\?",
    r"\x41", r"\xe9", r"\u00e9", r"\U0001F600", r"\0", r"\07", r"\012", r"\101", r"\377", r"\ ", r"\#", r"\é", r"\_",
    r"\x00", r"\x7f", r"\x80", r"\xff", r"\u212a", r"\x4b", r"\x6b",
]  # fmt: skip
ESCAPES = GOOD_ESCAPES + [
    r"\z", r"\x4", r"\u12", r"\U00110000", r"\U0001f60", r"\400", r"\1", r"\2", r"\8", r"\08", r"\18", r"\118", r"\p",
    r"\pL", r"\p{L}", r"\k", r"\k<n>", r"\c", r"\e", r"\h", r"\N", r"\N{BULLET}", r"\N{NOPE}", r"\%", r"\,", r"\:", r"\=",
    r"\<", r"\>", r"\"", r"\'", r"\~", r"\`", r"\@", r"\&", r"\!", r"\;", r"\G", r"\Q", r"\E", r"\R", r"\X", r"\i", r"\j",
    r"\l", r"\m", r"\o", r"\q", r"\y", r"\C", r"\F", r"\H", r"\I", r"\K", r"\L", r"\M", r"\O", r"\P", r"\T", r"\V", r"\Y",
    r"\g", r"\g<1>", r"\ud800", r"\u0000",
]  # fmt: skip
GOOD_CLASS_ITEMS = (
    list("abzAZ09_-^$.*+?{}()|/ :&~,kKsS") + ["é", "É", "\u212a", "\U0001f600", "\n", "\u017f"]
    + [r"\d", r"\D", r"\w", r"\W", r"\s", r"\S", r"\b", r"\n", r"\t", r"\]", r"\[", r"\\", r"\-", r"\^", r"\x41",
       r"\u00e9", r"\U0001F600", r"\0", r"\07", r"\101", r"\.", r"\$", r"\/", "a-z", "A-Z", "0-9", "a-f", "Z-a", "+-/",
       r"\x00-\x1f", r"\u0100-\U00010000", "é-ü", "k-s", "K-S", "A-z", "a-c", "X-b", r"\x41-\x5a", " -~", "0-z"]
)  # fmt: skip
CLASS_ITEMS = GOOD_CLASS_ITEMS + [
    "[", "]", r"\B", r"\A", r"\Z", r"\400", r"\8", r"\1", r"\p", r"\N{BULLET}", r"\é", "[:alpha:]", "[:digit:]", "z-a",
    r"\d-z", r"a-\d", "--", "&&", "||", "~~", "a-", "-a",
]  # fmt: skip
GOOD_QUANTS = ["*", "+", "?", "{2}", "{0}", "{1}", "{0,1}", "{1,}", "{,2}", "{,}", "{2,3}", "{", "{}", "{a}", "{0,0}",
               "{1,1}", "{3,5}", "{0,}", "{2,}", "{,1}", "{1,2}"]  # fmt: skip
QUANTS = GOOD_QUANTS + ["{3,2}", "{2,", "{ 2}", "{2 }", "{1,2,3}", "{02}", "{5,7}", "{10}", "{-1}", "{2}{3}", "*+", "++",
                        "?+", "**", "{2}+"]  # fmt: skip
GOOD_OPEN = ["(", "(", "(?:", "(?:", "(?:", "(?:", "(?i:", "(?s:", "(?m:", "(?x:", "(?a:", "(?-i:", "(?i-s:", "(?im:",
             "(?-x:", "(?is:", "(?-s:", "(?-m:", "(?=", "(?!", "(?<=", "(?<!"]  # fmt: skip
OPEN = GOOD_OPEN + ["(?<n>", "(?<m>", "(?P<n>", "(?P<q>", "(?u:", "(?L:", "(?>", "(?#", "(?",
                    "(?P", "(?P=n)", "(?(1)", "(?<1>", "(?<é>", "(?<a b>", "(?<>", "(?i-i:", "(?-:", "(?z:", "(?i",
                    "(?:(?i)", "(?<_x9>", "(?P>", "(?&", "(?'n'", "(?|", "(*", "(+"]  # fmt: skip
GOOD_PREFIX = ["", "", "", "", "", "", "^", "^", "^", "(?i)", "(?i)", "(?m)", "(?s)", "(?x)", "(?a)", "(?im)", "(?is)",
               "(?ix)", "(?i)(?m)", "(?#c)(?i)", "(?mx)", "(?ai)", "(?ms)", "(?i)^"]  # fmt: skip
PREFIX = GOOD_PREFIX + ["(?u)", "(?L)", "(?-i)", "(?i:)", "(?ui)", "(?z)", " (?i)", "(?x) (?i)"]


class Patterns:
    """Patterns made at random: most of what Python reads, some of what it does not."""

    def __init__(self, rng):
        self.rng = rng
        self.names = 0

    def one(self):
        rng = self.rng
        roll = rng.random()
        if roll < 0.06:  # noise
            alphabet = list("ab01\\[](){}*+?|^$.-,<>=!:P#ixsmu \n") + ["é"]
            return "".join(rng.choice(alphabet) for _ in range(rng.randint(1, 10)))
        good = roll < 0.8
        pattern = rng.choice(GOOD_PREFIX if good else PREFIX) + self.alternation(0, good)
        return pattern + ("$" if rng.random() < 0.3 else "")

    def alternation(self, depth, good):
        return "|".join(self.sequence(depth, good) for _ in range(self.rng.choice([1, 1, 1, 1, 2, 2, 3])))

    def sequence(self, depth, good):
        rng = self.rng
        parts = []
        for _ in range(rng.randint(0, 4)):
            atom = self.atom(depth, good)
            if rng.random() < 0.33:
                atom += rng.choice(GOOD_QUANTS if good else QUANTS) + rng.choice(["", "", "", "", "?"])
            if rng.random() < 0.03:
                atom = rng.choice([" ", "(?#x)", "(?#[)", "# c\n", " # [\n"]) + atom
            parts.append(atom)
        return "".join(parts)

    def atom(self, depth, good):
        rng = self.rng
        roll = rng.random()
        if roll < 0.32:
            return rng.choice(LITERALS)
        if roll < 0.50:
            return rng.choice(GOOD_ESCAPES if good else ESCAPES)
        if roll < 0.68:
            items = [rng.choice(GOOD_CLASS_ITEMS if good else CLASS_ITEMS) for _ in range(rng.randint(1, 4))]
            close = "]" if good or rng.random() < 0.9 else ""
            return "[" + rng.choice(["", "", "", "^", "^"]) + "".join(items) + close
        if roll < 0.75:
            return "."
        if roll < 0.80:
            return rng.choice(["^", "$", "$", r"\b", r"\B"])
        if depth > 2:
            return rng.choice(LITERALS)
        opener = rng.choice(GOOD_OPEN if good else OPEN)
        if good and rng.random() < 0.1:
            self.names += 1
            opener = rng.choice(["(?<g%d>", "(?P<g%d>"]) % self.names
        close = ")" if good or rng.random() < 0.9 else ""
        return opener + self.alternation(depth + 1, good) + close


def own_texts(pattern, rng, count):
    """Texts made of what a pattern is written with, which have a chance of matching it."""
    alphabet = [char for char in pattern if char not in "\\()[]{}?*+|^$" and not 0xD800 <= ord(char) <= 0xDFFF]
    alphabet = (alphabet or ["a"]) + list("ab \n")
    texts = ["".join(rng.choice(alphabet) for _ in range(rng.randint(1, 8))) for _ in range(count)]
    return texts + [text.swapcase() for text in texts[: count // 3]]


def pattern_cases(rng, count, hand):
    patterns = list(HAND_PATTERNS) if hand else []
    seen = set(patterns)
    made = Patterns(rng)
    while len(patterns) < count + (len(HAND_PATTERNS) if hand else 0):
        pattern = made.one()
        if pattern not in seen:
            seen.add(pattern)
            patterns.append(pattern)
    return [pattern_case(pattern, own_texts(pattern, rng, 6)) for pattern in patterns]


# A unit to repeat, a piece of text it matches, and the most copies Go counts inside it. The
# first of them match text of one length alone.
UNITS = [("x", "x", 1), ("[a-c]", "b", 1), ("(?:ab)", "ab", 1), (".", "é", 1), ("(x{2})", "x", 2), ("(?:x{7})", "x", 7),
         ("(?:(?:x{5}){5})", "x", 25), ("(?:x{400})", "x", 400), ("(?:x{501})", "x", 501), ("(?:x{1000})", "x", 1000),
         ("\\U0001F600", "\U0001f600", 1), ("(?:x|yy)", "x", 1), ("(?:x{1,3})", "x", 3), ("(?:x{0,40}y)", "y", 40),
         ("(?:x{0,1}y?)", "x", 1), ("(?:x{250}|y{3})", "x", 250), ("(?:x?){30}", "x", 30)]  # fmt: skip
FIXED_UNITS = 11
EDGES = [0, 1, 2, 3, 5, 141, 142, 143, 284, 499, 500, 501, 999, 1000, 1001, 1002, 1500, 1998, 1999, 2000, 2001, 2002,
         2535, 2999, 3000, 3001]  # fmt: skip


def count_cases(rng, count, hand):
    """Patterns with counts past what Go's regexp takes in one (a thousand, the counts of
    repeats inside one another multiplied), each searched in texts as long as the counts'
    edges and one more or fewer. Those for the file that is kept are ones Go's regexp,
    which follows every way a text may match at once, is quick with: tied to the start of
    the text, and of units of one length."""
    cases = []
    for _ in range(count):
        unit, piece, inside = rng.choice(UNITS[:FIXED_UNITS] if hand else UNITS)
        least, most = sorted(rng.choice(EDGES) if rng.random() < 0.8 else rng.randrange(3200) for _ in range(2))
        if inside > 100:  # counts that Go's regexp cannot nest at all
            least, most = least // 200, most // 200
        written = rng.choice(["{%d,%d}" % (least, most), "{%d}" % most, "{%d,}" % least, "{,%d}" % most])
        forms = ["^%s%s$", "^%s%s$", "^%s%s$", "^a%s%sb$", "^(?:%s%s|z)$"]
        pattern = rng.choice(forms if hand else [*forms, "%s%s$", "^(?:%s%s){2}$"]) % (unit, written)
        room = max(1, 1000 // inside)
        times = {0, 1, 2}
        for edge in (least, most, least * inside, most * inside, room, 2 * room, room * inside, (most - least), 2 * most):
            times.update(count for count in (edge - 1, edge, edge + 1) if count >= 0)
        times.update(rng.randrange(2 * most * inside + 2) for _ in range(3))
        longest = 8000 // len(piece)
        cases.append(pattern_case(pattern, [], piece, sorted(count for count in times if count <= longest)[:40]))
    return cases


# Schemas: what Python did -----------------------------------------------------------------


class GoRe:
    """Python's re as this package's patterns go: a pattern Go's regexp cannot do, and one
    Python fails on, is one that cannot be read."""

    error = re.error
    ASCII = re.ASCII
    fullmatch = staticmethod(re.fullmatch)
    Pattern = re.Pattern

    @staticmethod
    def compile(python, flags=0):
        try:
            read = re.compile(python, flags)
        except FAILS:
            raise re.error("fails") from None
        if needs(python):
            raise re.error("not for Go's regexp")
        return read


def made_schema(text, name, here):
    """The schema, or {"refused", "hint"}; with ``here`` as this package reads patterns."""
    json_schema.re = GoRe if here else re
    try:
        return json_schema.Schema.from_text(text, name)
    except InputError as exc:
        return {"refused": str(exc), "hint": exc.hint or ""}
    except FAILS as exc:
        return {"crash": type(exc).__name__}
    finally:
        json_schema.re = re


def schema_case(text, name, documents):
    case = {"schema": text, "name": name}
    schema = made_schema(text, name, here=False)
    here = made_schema(text, name, here=True)
    if isinstance(schema, dict):
        case.update(schema)
    else:
        case["documents"] = []
        case["results"] = []
        for document in documents:
            try:
                read = json_text.parse(document).documents
            except InputError:
                continue
            found = [
                [list(problem.path), problem.key, problem.severity, problem.rule, problem.message]
                for each in read
                for problem in schema.check(each)
            ]
            case["documents"].append(document)
            case["results"].append(found)
    if isinstance(here, dict) and here != schema:
        case["here"] = here
    return case


# Schemas: which ---------------------------------------------------------------------------


class Raw:
    """A number written as given: 10.0 stays 10.0."""

    def __init__(self, text):
        self.text = text


def written(value):
    if isinstance(value, Raw):
        return value.text
    if isinstance(value, dict):
        return "{" + ", ".join(json.dumps(key) + ": " + written(item) for key, item in value.items()) + "}"
    if isinstance(value, list):
        return "[" + ", ".join(written(item) for item in value) + "]"
    return json.dumps(value)


NUMBERS = ["0", "-0", "1", "2", "3", "5", "7", "10", "10.0", "1e1", "1.5", "-3", "3.0", "2.5", "1e400", "-1e400",
           "9007199254740993", "9007199254740992.0", "9007199254740992", "123456789012345678901234567890", "1.0e30", "0.1",
           "0.30000000000000004", "100", "1E2", "-0.0", "4", "6", "1e-7", "12345678901234567890.0", "-1", "0.5", "2.0",
           "1e16", "1e15", "123456789.123", "-2.5", "8", "9", "4.0", "6.0", "1e30", "1000000000000000000000000000000"]  # fmt: skip
WHOLE = ["0", "1", "2", "3", "5", "10", "100", "123456789012345678901234567890"]
KEYS = ["a", "b", "name", "kind", "type", "é", "odd.key", "a b", "Name", "x", "1", "", "status", "severity", "ab", "naem",
        "TYPE", "nme", "k", "items", "a/b", "c~d", "ü", "日本", 'with"quote', "back\\slash", "$ref"]  # fmt: skip
TEXTS = ["", "a", "A", "abc", "ABC", "é", "line\nbreak", "two\nlines\n", "none", "None", "NONE", "http", "Http", "HTTP",
         "x" * 40, "yes", "1", " ", "tab\t", 'q"uote', "it's", "htpp", "Htp", "nonee", "abd", "T1234", "T12", "PT1H",
         "日本語", "ÉCOLE", "école", "a b", "#x", "- x", "x: y", "null", "true", "10", "1.5", "~", "@", "*", "!t", "%",
         "\u2028", "\x7f", "a\tb", "é\n", "\r", "x\ry", "\U0001f600", "a\U0001f600", "aé", "long " * 12,
         "three\nline\ntext"]  # fmt: skip
PATTERNS = ["^a", "b$", "^[a-z]+$", "^\\d+$", "^\\w+$", "é", "^.{2,3}$", "^(?<n>a)b$", "^T\\d{4}(\\.\\d{3})?$", "\\s",
            "^\\S*$", "^[A-Z]", "(?i)^http$", "^$", ".", "^[^\\r\\n]*$", "a|b", "^x{1,40}$", "\\bé", "[$]", "^a\\$$",
            "(unclosed", "a**", "(?=a)", "\\1", "\\p{L}", "[z-a]", "a{2}+", "(?<=a)b", "\\N{BULLET}", "x{4294967295}",
            "^é+$", "(?u)a", "(?>a)", "x{2000000}"]  # fmt: skip
GOOD_PATTERNS = 21
TYPES = ["string", "integer", "number", "boolean", "null", "object", "array"]
REFS = ["#", "#/$defs/a", "#/$defs/b", "#/$defs/c", "#/definitions/d", "#/$defs/a~1b", "#/$defs/c~0d", "#/$defs/e%20f",
        "#/$defs/%C3%A9", "#/$defs/é", "#/x-lists/0", "#/x-lists/1", "#/$defs/loop", "#/$defs/num", "#/$defs/true",
        "#/$defs/a", "#/$defs/b", "#/$defs/c", "#/properties/a", "#/properties/name", "#/allOf/0", "#/anyOf/1",
        "#/$defs/missing", "other.json", "other.json#/x", "http://example.org/x", "#anchor", "#/$defs/a/properties/k",
        "#/$defs/a/type", "#/x-lists/01", "#/x-lists/9", "#/x-lists/x", "#/$defs/loop2", "https://example.org/s.json",
        "https://example.org/s.json#", "https://example.org/s.json#/$defs/a", "https://example.org/s.json#/$defs/b",
        "#/", "#//", "#/$defs", "#/$defs/a/", "#/%24defs/a", "#/$defs/e f", "#/$defs/a~2b", "#/$defs/%zz", "#/$defs/a~",
        "", "#/$defs/true", "#/$defs/num", "#/$defs/%C3", "#/$defs/%E2%82", "#/x-lists/-1", "#/x-lists/+1",
        "#/x-lists/1 ", "#/x-lists/\u0661", "#/x-lists/1_0", "#/x-lists/0x1", "#/x-lists/", "#/$defs/a#b",
        "#/$defs/c~01d", "#/$defs/c~10d"]  # fmt: skip
GOOD_REFS = 18
DESCRIPTIONS = ["A thing.", "  Two\n   lines.  ", " . ", "", "No stop", "Ends twice..", "tab\there", "é à", 5, None, ["x"]]
REFUSED = ["unevaluatedProperties", "unevaluatedItems", "prefixItems", "additionalItems", "contains", "minContains",
           "maxContains", "dependentRequired", "dependentSchemas", "$dynamicRef", "$dynamicAnchor", "$recursiveRef",
           "$recursiveAnchor"]  # fmt: skip
KEYWORDS = (
    ["type"] * 6 + ["enum"] * 4 + ["const"] * 3 + ["required"] * 3 + ["properties"] * 6 + ["patternProperties"] * 2
    + ["additionalProperties"] * 3 + ["items"] * 3 + ["anyOf"] * 3 + ["oneOf"] * 3 + ["$ref"] * 3 + ["description"] * 2
    + ["pattern"] * 2 + ["uniqueItems"] * 2 + ["minimum"] * 2 + ["maximum"] * 2
    + ["minItems", "maxItems", "minLength", "maxLength", "minProperties", "maxProperties", "deprecated",
       "exclusiveMinimum", "exclusiveMaximum", "multipleOf", "allOf", "not", "if", "then", "else", "title", "default",
       "format", "x-custom", "$comment", "refused", "additionalItems", "propertyNames", "propertyNames", "dependencies",
       "dependencies"]
)  # fmt: skip


class Schemas:
    """Schemas made at random from every keyword, and documents that go some way to fit."""

    def __init__(self, rng):
        self.rng = rng

    def value(self, depth=0):
        rng = self.rng
        roll = rng.random()
        if roll < 0.08:
            return None
        if roll < 0.16:
            return rng.choice([True, False])
        if roll < 0.40:
            return Raw(rng.choice(NUMBERS))
        if roll < 0.72 or depth > 2:
            return rng.choice(TEXTS)
        if roll < 0.86:
            return [self.value(depth + 1) for _ in range(rng.randint(0, 4))]
        return {rng.choice(KEYS): self.value(depth + 1) for _ in range(rng.randint(0, 4))}

    def bad(self):
        """Something a keyword should not hold."""
        return self.rng.choice([None, True, False, Raw("5"), Raw("-1"), Raw("1.5"), Raw("0"), Raw("2.0"), "x", "1", [],
                                {}, ["x"], [Raw("1")], {"a": Raw("1")}, [None], "string"])  # fmt: skip

    def node(self, depth, wrong):
        """A schema. ``wrong`` is how likely each keyword is to hold what it should not."""
        rng = self.rng
        roll = rng.random()
        if roll < 0.05:
            return rng.choice([True, False])
        if roll < 0.05 + wrong / 3:
            return self.bad()
        found = {}
        for _ in range(rng.choice([1, 1, 2, 2, 2, 3, 3, 4, 5])):
            self.keyword(found, rng.choice(KEYWORDS), depth, wrong)
        return found

    def sub(self, depth, wrong):
        if depth < 3:
            return self.node(depth + 1, wrong)
        return self.rng.choice([True, False, {}, {"type": self.rng.choice(TYPES)}])

    def keyword(self, found, keyword, depth, wrong):
        rng = self.rng
        oops = rng.random() < wrong
        if keyword == "type":
            names = rng.choice(TYPES) if rng.random() < 0.7 else rng.sample(TYPES, rng.randint(1, 3))
            if isinstance(names, list) and rng.random() < 0.1:
                names.append(rng.choice(TYPES))
            found[keyword] = self.bad() if oops else names
        elif keyword == "enum":
            found[keyword] = self.bad() if oops else [self.value(2) for _ in range(rng.randint(0, 5))]
        elif keyword == "const":
            found[keyword] = self.value(1)
        elif keyword == "required":
            found[keyword] = self.bad() if oops else [rng.choice(KEYS) for _ in range(rng.randint(0, 3))]
        elif keyword in ("properties", "patternProperties"):
            names = KEYS if keyword == "properties" else PATTERNS[:GOOD_PATTERNS] + (PATTERNS if rng.random() < wrong else [])
            found[keyword] = (
                self.bad() if oops else {rng.choice(names): self.sub(depth, wrong) for _ in range(rng.randint(0, 4))}
            )
        elif keyword in ("additionalProperties", "not", "if", "then", "else"):
            found[keyword] = False if keyword == "additionalProperties" and rng.random() < 0.5 else self.sub(depth, wrong)
        elif keyword == "propertyNames":
            found[keyword] = self.bad() if oops else rng.choice([
                {"enum": rng.sample(KEYS, rng.randint(0, 6))}, {"const": rng.choice(KEYS)}, {"$ref": rng.choice(REFS[:GOOD_REFS])},
                {"pattern": rng.choice(PATTERNS[:GOOD_PATTERNS])}, {"maxLength": Raw("3")}, self.sub(depth, wrong)])  # fmt: skip
        elif keyword == "dependencies":
            found[keyword] = self.bad() if oops else {
                rng.choice(KEYS): [rng.choice(KEYS) for _ in range(rng.randint(0, 3))] if rng.random() < 0.5 else self.sub(depth, wrong)
                for _ in range(rng.randint(0, 4))
            }  # fmt: skip
        elif keyword == "items":
            found[keyword] = [self.sub(depth, wrong)] if oops else self.sub(depth, wrong)
        elif keyword in ("minItems", "maxItems", "minLength", "maxLength", "minProperties", "maxProperties"):
            found[keyword] = self.bad() if oops else Raw(rng.choice(WHOLE[:5] if rng.random() < 0.9 else WHOLE))
        elif keyword in ("uniqueItems", "deprecated"):
            found[keyword] = self.bad() if oops else rng.choice([True, True, False])
        elif keyword in ("minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum"):
            found[keyword] = self.bad() if oops else Raw(rng.choice(NUMBERS))
        elif keyword == "multipleOf":
            found[keyword] = self.bad() if oops else Raw(rng.choice(["1", "2", "3", "5", "10", "100", "7"]))
        elif keyword == "pattern":
            found[keyword] = self.bad() if oops else rng.choice(PATTERNS[:GOOD_PATTERNS] + (PATTERNS if rng.random() < wrong else []))
        elif keyword in ("allOf", "anyOf", "oneOf"):
            found[keyword] = rng.choice([[], self.bad()]) if oops else self.forms(depth, wrong)
        elif keyword == "$ref":
            found[keyword] = self.bad() if oops else rng.choice(REFS[:GOOD_REFS] + (REFS if rng.random() < 0.15 + wrong else []))
        elif keyword == "description":
            found[keyword] = rng.choice(DESCRIPTIONS)
        elif keyword == "refused":
            if oops:
                found[rng.choice(REFUSED)] = self.sub(depth, wrong)
        elif keyword == "additionalItems":
            if rng.random() < 0.3:
                found[keyword] = self.sub(depth, wrong)
        else:
            found[keyword] = rng.choice(["T", {"type": 5}, 1, None, [{"$ref": "nowhere"}]])

    def forms(self, depth, wrong):
        rng = self.rng
        roll = rng.random()
        if roll < 0.15:  # forms that only name the keys they need
            return [
                {
                    "required": [rng.choice(KEYS) for _ in range(rng.randint(0, 2))],
                    **({"title": "T"} if rng.random() < 0.3 else {}),
                    **({"minProperties": Raw("1")} if rng.random() < 0.1 else {}),
                }
                for _ in range(rng.randint(1, 3))
            ]
        if roll < 0.45:  # forms told apart by a key each fixes
            key = rng.choice(["type", "kind", "a"])
            return [
                {
                    "properties": {
                        key: rng.choice([{"const": rng.choice(TEXTS[:14])}, {"enum": rng.sample(TEXTS[:14], 2)},
                                         {"$ref": rng.choice(REFS[:4])}, {"const": Raw(rng.choice(NUMBERS[:9]))}]),
                        **({rng.choice(KEYS): self.sub(depth, wrong)} if rng.random() < 0.5 else {}),
                    },
                    **({"required": [key]} if rng.random() < 0.5 else {}),
                    **({"type": "object"} if rng.random() < 0.5 else {}),
                }
                for _ in range(rng.randint(1, 4))
            ]  # fmt: skip
        return [self.sub(depth, wrong) for _ in range(rng.randint(1, 4))]

    def schema(self, wrong):
        rng = self.rng
        top = self.node(0, wrong)
        if not isinstance(top, dict):
            return top
        top["$defs"] = {
            "a": self.node(1, wrong), "b": self.node(2, wrong), "c": {"type": rng.choice(TYPES)},
            "a/b": {"type": "string"}, "c~d": {"type": "integer"}, "e f": {"const": Raw("1")}, "é": {"minLength": Raw("2")},
            "loop": {"$ref": "#/$defs/loop2"}, "loop2": {"$ref": "#/$defs/loop"}, "true": True,
            "num": {"enum": [Raw("10"), Raw("2.5"), "a"]},
        }  # fmt: skip
        top["x-lists"] = [{"type": "string"}, {"minimum": Raw("3")}]
        top["definitions"] = {"d": self.node(2, wrong)}
        if rng.random() < 0.2:
            top["$id"] = rng.choice(["https://example.org/s.json", "https://example.org/s.json#", "#", "", 5])
        return top

    def instance(self, found, root, depth=0):
        """A value that goes some way to fitting a schema, to reach what lies inside it."""
        rng = self.rng
        if not isinstance(found, dict) or depth > 4 or rng.random() < 0.12:
            return self.value(depth)
        ref = found.get("$ref")
        if isinstance(ref, str) and ref.startswith("#/") and rng.random() < 0.7:
            target = root
            for part in ref[2:].split("/"):
                part = part.replace("~1", "/").replace("~0", "~").replace("%20", " ")
                target = target.get(part) if isinstance(target, dict) else None
            if isinstance(target, dict):
                return self.instance(target, root, depth + 1)
        if "const" in found and rng.random() < 0.6:
            return self.near(found["const"])
        if isinstance(found.get("enum"), list) and found["enum"] and rng.random() < 0.7:
            return self.near(rng.choice(found["enum"]))
        for keyword in ("anyOf", "oneOf", "allOf"):
            if isinstance(found.get(keyword), list) and found[keyword] and rng.random() < 0.6:
                return self.instance(rng.choice(found[keyword]), root, depth + 1)
        kind = self.kind(found)
        if kind == "object":
            return self.mapping(found, root, depth)
        if kind == "array":
            made = [self.instance(found.get("items"), root, depth + 1) for _ in range(rng.randint(0, 4))]
            if made and rng.random() < 0.3:
                made.append(made[rng.randrange(len(made))])
            return made
        if kind == "string":
            return rng.choice(TEXTS)
        if kind in ("number", "integer"):
            return Raw(rng.choice(NUMBERS))
        if kind == "boolean":
            return rng.choice([True, False])
        if kind == "null":
            return None
        return self.value(depth)

    def kind(self, found):
        kinds = found.get("type")
        if isinstance(kinds, str):
            return kinds
        if isinstance(kinds, list) and kinds and all(isinstance(kind, str) for kind in kinds):
            return self.rng.choice(kinds)
        for kind, keywords in (
            ("object", ("properties", "required", "additionalProperties", "patternProperties", "minProperties")),
            ("array", ("items", "minItems", "maxItems", "uniqueItems")),
            ("string", ("minLength", "maxLength", "pattern")),
            ("number", ("minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "multipleOf")),
        ):
            if any(keyword in found for keyword in keywords):
                return kind
        return None

    def mapping(self, found, root, depth):
        rng = self.rng
        made = {}
        properties = found.get("properties") if isinstance(found.get("properties"), dict) else {}
        for name, sub in properties.items():
            if rng.random() < 0.75:
                made[name if rng.random() < 0.9 else self.misspelt(name)] = self.instance(sub, root, depth + 1)
        required = found.get("required") if isinstance(found.get("required"), list) else []
        for name in required:
            if isinstance(name, str) and rng.random() < 0.7 and name not in made:
                made[name] = self.value(depth + 1)
        for _ in range(rng.choice([0, 0, 0, 1, 2])):
            made[rng.choice(KEYS + TEXTS[:8])] = self.value(depth + 1)
        return made

    def misspelt(self, name):
        return self.rng.choice([name.upper(), name + "s", name[:-1], name.swapcase(), name[1:], name + name[-1:], "x" + name])

    def near(self, wanted):
        if isinstance(wanted, str) and self.rng.random() < 0.5:
            return self.misspelt(wanted) if wanted else "x"
        if isinstance(wanted, Raw) and self.rng.random() < 0.3:
            return Raw(self.rng.choice(NUMBERS))
        return wanted


HAND_SCHEMAS = [
    # (schema, documents): the Python's own tests, and what the generated ones seldom reach
    ('{"type": "object", "properties": {"name": {"type": "string"}, "version": {"const": "v1.9"}}, "propertyNames": {"enum":'
     ' ["name", "version", "$schema"]}}', ['{"name": "x", "versoin": "v1.9"}', '{"name": "x", "version": "v1.9", "$schema": "s"}']),
    ('{"definitions": {"keys": {"enum": ["a", "b"]}}, "propertyNames": {"$ref": "#/definitions/keys"}}', ['{"a": 1, "c": 2}']),
    ('{"propertyNames": {"pattern": "^[a-z]+$", "maxLength": 3}}', ['{"ok": 1, "Bad": 2, "long": 3, "LONGER": 4}']),
    ('{"propertyNames": {"enum": [1, "a", null]}}', ['{"a": 1, "1": 2, "b": 3}']),
    ('{"propertyNames": {"enum": []}}', ['{"a": 1}', "{}"]),
    ('{"propertyNames": false}', ['{"a": 1}', "{}", "[1]"]),
    ('{"propertyNames": {"deprecated": true}}', ['{"a": 1}']),
    ('{"propertyNames": {"enum": ["a"]}, "propertyNames ": 1, "minProperties": 3}', ['{"b": 1}']),
    ('{"properties": {"a": {}}, "additionalProperties": false, "propertyNames": {"enum": ["a"]}}', ['{"b": 1}']),
    ('{"additionalProperties": {"additionalProperties": false}, "propertyNames": {"enum": ["a"]}}', ['{"b": {"c": 1}, "d": {}}']),
    ('{"dependencies": {"a": ["b"], "c": {"properties": {"c": {"type": "number"}}}}}',
     ['{"a": 1, "b": 2}', '{"b": 2}', '{"a": 1}', '{"c": "x"}', '{"c": 1}', "[]"]),
    ('{"dependencies": {"a": [], "b": ["a", "c", "d"], "c": false, "d": true}}', ['{"b": 1}', '{"b": 1, "c": 2, "d": 3}']),
    ('{"dependencies": ["a"]}', []), ('{"dependencies": {"a": ["b", 1]}}', []), ('{"dependencies": {"a/b": 5}}', []),
    ('{"dependencies": {"a": {"contains": {}}}}', []), ('{"propertyNames": 5}', []), ('{"dependentRequired": {}}', []),
    ('{"type": "object"}', ["[]", "{}"]),
    ('{"$defs": {"a/b": {"type": "string"}, "c~d": {"type": "integer"}, "e f": {"const": 1}}, "allOf": [{"minimum": 3}],'
     ' "properties": {"slash": {"$ref": "#/$defs/a~1b"}, "tilde": {"$ref": "#/$defs/c~0d"}, "space": {"$ref":'
     ' "#/$defs/e%20f"}, "item": {"$ref": "#/allOf/0"}, "root": {"$ref": "#"}}}',
     ['{"slash": 1, "tilde": "x", "space": 2, "item": 1, "root": 2}']),
    ('{"allOf": [true], "properties": {"a": {"$ref": "#/allOf/1"}}}', []),
    ('{"properties": {"a": {"$ref": "#/properties/a/type/x"}}}', []),
    ('{"$id": "https://example.org/s.json#", "$defs": {"n": {"type": "integer"}}, "properties": {"a": {"$ref":'
     ' "https://example.org/s.json#/$defs/n"}}}', ['{"a": "x"}', '{"a": 1}']),
    ('{"title": "T", "format": "email", "x-custom": {"type": 5}, "default": 1}', ['"not an email"']),
    ('{"enum": ["on"]}', ['"off"', '"on"', '"On"']),
    ('{"type": "integer", "multipleOf": 5}', ["10.0", "10", "7", "7.5", "1e400", "12345678901234567890", "1e30", "-0.0"]),
    ('{"multipleOf": 2}', ["3.5", "4.0", "3", "1e22", "123456789012345678901234567891", "-4", "0"]),
    ('{"const": 1}', ["true", "1.0", "1", "1.5", '"1"', "null"]),
    ('{"const": {"a": 1, "b": [1, 2]}}', ['{"b": [1, 2.0], "a": 1}', '{"a": 1, "b": [1, 3]}', '{"a": 1}']),
    ('{"const": [1, 2]}', ["[1]", "[1, 2]", "[2, 1]"]),
    ('{"uniqueItems": true}', ['[1, true, "1", {"a": 1}, {"a": true}]', "[1, 1.0]", '[{"a": 1, "b": 2}, {"b": 2, "a": 1}]',
                               "[[], []]", "[null, null, 0, false, 0.0]", "[9007199254740993, 9007199254740992.0]"]),
    ('{"anyOf": [{"minimum": 3}, {"type": "string"}, false]}', ["1", "5", '"a"', "null"]),
    ('{"oneOf": [{"type": "integer", "minimum": 3}, {"type": "integer", "maximum": 0}]}', ["1", "5", "-1", '"a"']),
    ('{"anyOf": [false, {"type": ["string", "null"]}, {"type": "string"}]}', ["5", "null"]),
    ('{"anyOf": [false, false]}', ["5"]),
    ('{"anyOf": [{"type": ["string", "string"]}, {"type": ["null", "string"]}]}', ["5"]),
    ('{"anyOf": [{"required": ["a", "b"]}, {"required": ["c"], "title": "C"}]}', ["{}", '{"c": 1}', "5"]),
    ('{"anyOf": [{"required": ["a"]}, {"required": ["c"], "minProperties": 2}]}', ["{}"]),
    ('{"anyOf": [{"required": ["a"]}, true, {"required": []}]}', ["{}"]),
    ('{"if": {"type": "string"}, "then": {"minLength": 2}}', ["5", '"a"', '"ab"']),
    ('{"if": {"type": "string"}, "else": {"minimum": 2}}', ['"a"', "1", "3"]),
    ('{"properties": {"old": {"deprecated": true}}}', ['{"old": 1}', "{}"]),
    ('{"type": "string", "description": "  Two\\n   lines.  "}', ["1"]),
    ('{"type": "string", "description": " . "}', ["1"]),
    ('{"properties": {"severity": true, "status": true}, "additionalProperties": false}',
     ['{"Severity": 1}', '{"sevrity": 1}', '{"sev": 1}', '{"zz": 1}', '{"é": 1, "": 2}']),
    ('{"properties": {"ac": true, "ab": true}, "additionalProperties": false}', ['{"Ab": 1}', '{"a": 1}']),
    ('{"properties": {"only": true}, "additionalProperties": false}', ['{"zzzz": 1}']),
    ('{"patternProperties": {"^x-": true, "^y": {"type": "string"}}, "additionalProperties": false}',
     ['{"x-a": 1, "y": 2, "z": 3}']),
    ('{"additionalProperties": false}', ['{"a": 1}', "{}"]),
    ('{"additionalProperties": {"type": "string"}, "properties": {"a": true}}', ['{"a": 1, "b": 2, "c": "x"}']),
    ('{"minLength": 3, "maxLength": 4}', ['""', '"é"', '"éé"', '"日本語"', '"abcde"', '"\U0001f600\U0001f600"', '"a\\nb\\nc\\nd\\n"']),
    ('{"minItems": 2, "maxItems": 3}', ["[]", "[1]", "[1, 2, 3, 4]", "[1, 2]"]),
    ('{"minProperties": 2, "maxProperties": 2}', ["{}", '{"a": 1}', '{"a": 1, "b": 2, "c": 3}']),
    ('{"minimum": 10, "exclusiveMaximum": 10.0}', ["10", "10.0", "9", "9.99", "11", "1e400", "-1e400"]),
    ('{"exclusiveMinimum": 9007199254740992.0, "maximum": 9007199254740993}',
     ["9007199254740992", "9007199254740993", "9007199254740994", "9007199254740992.0", "9007199254740994.0"]),
    ('{"enum": [10, 2.5, "a", null, true, [1], {"k": 1}]}',
     ["10.0", "2.5", "3", '"A"', "false", "[1.0]", '{"k": 1.0}', '{"k": 2}', "[]"]),
    ('{"enum": []}', ["1"]),
    ('{"enum": ["None", "none", "NONE", "Fixed", 1, "1"]}', ['"nonee"', '"fixd"', "2"]),
    ('{"not": {"type": "string"}, "description": "Not text."}', ['"a"', "1"]),
    ('{"not": {"$ref": "#"}}', ["1"]),
    ('{"allOf": [{"$ref": "#"}], "type": "object", "properties": {"child": {"$ref": "#"}}}',
     ['{"child": {"child": 5}}', "5"]),
    ('{"$ref": "#/$defs/a", "$defs": {"a": {"$ref": "#/$defs/b"}, "b": {"$ref": "#/$defs/a", "type": "string"}}}', ["1"]),
    ('{"oneOf": [{"type": "integer"}, {"minimum": 3}, {"multipleOf": 5}]}', ["10", "2", "4", "2.5", '"x"']),
    ('{"oneOf": [{"properties": {"type": {"const": "a"}, "n": {"type": "integer"}}}, {"properties": {"type": {"const":'
     ' "b"}, "n": {"type": "string"}}}, {"properties": {"type": {"enum": ["c", "C", "a"]}}}]}',
     ['{"type": "a", "n": "x"}', '{"type": "b", "n": 1}', '{"type": "d"}', '{"type": "B"}', '{"type": 5}', '{"n": 1}',
      '{"type": "a", "n": 1}', '{"type": "c"}']),
    ('{"anyOf": [{"properties": {"a": {"const": 1}, "b": {"const": 2}}}, {"properties": {"a": {"const": 3}, "b":'
     ' {"const": 4}}, "required": ["z"]}]}', ['{"a": 3, "b": 9}', '{"a": 1, "b": 9}', '{"a": 9, "b": 9}', '{"a": 1, "b": 2}']),
    ('{"anyOf": [{"$ref": "#/$defs/x"}, {"$ref": "#/$defs/y"}], "$defs": {"x": {"$ref": "#/$defs/x2"}, "x2": {"type":'
     ' "object", "properties": {"k": {"$ref": "#/$defs/kx"}}}, "kx": {"const": "x"}, "y": {"type": ["array", "null"]}}}',
     ['{"k": "y"}', '{"k": "x"}', "[]", "5", '"t"']),
    ('{"properties": {"a b": {"type": "string"}, "é": {"type": "integer"}, "1": {"type": "null"}, "": {"const": 0},'
     ' "x.y": {"items": {"type": "boolean"}}}}', ['{"a b": 1, "é": "x", "1": 0, "": 1, "x.y": [true, 0, "no"]}']),
    ('{"items": {"items": {"type": "integer"}}}', ["[[1, 1.0, 1.5], [], [[2]], 3]"]),
    ('{"type": ["integer", "string"], "pattern": "^a", "minimum": 2}', ['"b"', "1", "1.5", "null"]),
    ('{"pattern": "^\\\\S+$", "description": "No space"}', ['"a b"', '"a\\u000bb"', '"ab"', '"a\\u00a0b"']),
    ('{"required": ["a", "a", "b"], "properties": {"a": {"description": "The A."}, "b": false}}', ["{}", '{"b": 1}']),
    ('{"type": "nope"}', []), ('{"type": []}', []), ('{"type": ["string", 5]}', []), ("[]", []), ("5", []), ("null", []),
    ('"x"', []), ("true", ["1"]), ("false", ["1"]), ('{"properties": {"a": 5}}', []), ('{"properties": []}', []),
    ('{"allOf": []}', []), ('{"anyOf": {}}', []), ('{"oneOf": [5]}', []), ('{"items": [{}]}', []), ('{"not": []}', []),
    ('{"minItems": -1}', []), ('{"minLength": 1.0}', []), ('{"maxProperties": true}', []), ('{"minimum": "1"}', []),
    ('{"exclusiveMinimum": true}', []), ('{"exclusiveMaximum": false}', []), ('{"maximum": true}', []),
    ('{"uniqueItems": 1}', []), ('{"deprecated": "yes"}', []), ('{"$ref": 5}', []), ('{"enum": {}}', []),
    ('{"required": "a"}', []), ('{"required": [1]}', []), ('{"pattern": 5}', []), ('{"multipleOf": 0}', []),
    ('{"multipleOf": 2.0}', []), ('{"multipleOf": true}', []), ('{"contains": {}}', []), ('{"prefixItems": []}', []),
    ('{"additionalItems": false}', ["[1]"]), ('{"items": {}, "additionalItems": false}', ["[1]"]),
    ('{"additionalItems": false, "items": [{}]}', []), ('{"items": [{}], "additionalItems": false}', []),
    ('{"$ref": "other.json"}', []), ('{"$ref": "#anchor"}', []), ('{"$ref": "#/nowhere"}', []),
    ('{"$ref": "#/$defs/a%2Fb", "$defs": {"a/b": {"type": "null"}}}', ["1"]),
    ('{"pattern": "(unclosed"}', []), ('{"patternProperties": {"[": {}}}', []), ('{"pattern": "(?=a)"}', ['"a"']),
    ('{"pattern": "(a)\\\\1"}', ['"aa"']), ('{"properties": {"k": {"pattern": "a*+"}}}', ['{"k": "a"}']),
    ('{"patternProperties": {"(?<!x)y": {}}}', ['{"y": 1}']), ('{"pattern": "x{4294967295}"}', ['"x"']),
    ('{"pattern": "(?u)x"}', ['"x"']), ('{"pattern": "\\\\N{BULLET}"}', ['"\\u2022"']),
    ('{"pattern": "^(?<year>[0-9]{4})$"}', ['"2026"', '"26"']),
    ('{"definitions": {"x": {"unevaluatedProperties": false}}}', []),
    ('{"$defs": {"host-list": {"contains": {}}}, "properties": {"a": {"$ref": "#/$defs/host-list"}}}', []),
    ('{"properties": {"a": {"$ref": "#/$defs/host-list"}}, "$defs": {"host-list": {"contains": {}}}}', []),
    ('{"x~y/z": 1, "properties": {"a~b/c": {"type": 7}}}', []),
    ("", []), ("{", []), ('{"a": 1}\n{"b": 2}\n', []), ('{"type": "object",}', []), ("// c\n{}", []),
    ('{"$id": "https://example.org/s.json", "type": "object", "properties": {"a": {"$ref": "https://example.org/s.json"},'
     ' "b": {"$ref": "https://example.org/s.json#"}, "c": {"$ref": "#"}}}', ['{"a": {"b": {"c": 5}}}', '{"a": 1}', "{}"]),
    ('{"$id": "#", "properties": {"a": {"$ref": "#"}}, "type": "object"}', ['{"a": 1}']),
    ('{"$id": 5, "properties": {"a": {"$ref": "5"}}}', []),
    ('{"$id": "https://example.org/s.json", "$ref": "https://example.org/s.jsonx"}', []),
    ('{"$id": "https://example.org/s.json", "$ref": "https://example.org/s.json#anchor"}', []),
    ('{"$id": "s", "$defs": {"t": {"type": "string"}}, "items": {"$ref": "s#/$defs/t"}}', ["[1]"]),
    ('{"$id": "s##", "$defs": {"t": {"type": "string"}}, "items": {"$ref": "s#/$defs/t"}}', ["[1]"]),
    ('{"anyOf": [{"$ref": "#/$defs/t"}, {"$ref": "#/$defs/u"}], "$defs": {"t": true, "u": {"$ref": "#/$defs/v"},'
     ' "v": {"type": "null"}}}', ["1"]),
    ('{"anyOf": [{"$ref": "#/$defs/u"}, {"type": "string"}], "$defs": {"u": {"$ref": "#/$defs/v"}, "v": false}}', ["1"]),
    ('{"anyOf": [{"$ref": "#/$defs/u"}, {"type": "string"}], "$defs": {"u": {"$ref": "#/$defs/u"}}}', ["1", '"x"']),
    ('{"oneOf": [{"$ref": "#/$defs/u"}, {"$ref": "#/$defs/u"}], "$defs": {"u": {"type": ["string", "null"]}}}',
     ["1", '"x"', "null"]),
    *[
        ('{"allOf": [true, {"type": "string"}], "properties": {"a": {"$ref": "#/allOf/%s"}}}' % item, ['{"a": 1}'])
        for item in ["1", "01", "%31", "0", "2", "x", "-1", "+1", "1 ", " 1", "", "1.0", "1e0", "\u0661", "1_0", "0x1",
                     "99999999999999999999", "1/0", "1/type", "1~0", "1\\n", "000000000000000000000000000000000000001"]
    ],
]  # fmt: skip


def schema_cases(rng, count, hand):
    cases = []
    if hand:
        for number, (text, documents) in enumerate(HAND_SCHEMAS):
            cases.append(schema_case(text, f"hand{number}.json", documents))
    made = Schemas(rng)
    for number in range(count):
        wrong = rng.choice([0, 0, 0, 0, 0.01, 0.03, 0.1])
        schema = made.schema(wrong)
        documents = [written(made.instance(schema, schema)) for _ in range(6)] + [written(made.value())]
        cases.append(schema_case(written(schema), f"s{number}.json", documents))
    return cases


# Real schemas and documents ------------------------------------------------------------------

JUNK = [None, True, False, 0, 1, 1.5, -3, 10.0, 2**70, "", "x", "PT1H", "high", "T1234", "T12", [], {}, ["a"], {"a": 1},
        "Http", "http", "Foreach", "none", "é", "a\nb", "@parameters('x')", {"type": "Http"}, {"type": "nope"}, [1, 1],
        {"inputs": {}}, "String", "string", 3, -1, 1e30, "medium", "Medium", "enabled", {"runAfter": {}}]  # fmt: skip


def paths(value, path=()):
    yield path
    if isinstance(value, dict):
        for key, item in value.items():
            yield from paths(item, (*path, key))
    elif isinstance(value, list):
        for number, item in enumerate(value):
            yield from paths(item, (*path, number))


def broken(document, rng):
    """``document`` with one to three of its values changed, dropped, added to or misnamed."""
    document = copy.deepcopy(document)
    for _ in range(rng.randint(1, 3)):
        found = [path for path in paths(document) if path]
        if not found:
            return copy.deepcopy(rng.choice(JUNK))
        path = rng.choice(found)
        parent = document
        for step in path[:-1]:
            parent = parent[step]
        last = path[-1]
        junk, roll = copy.deepcopy(rng.choice(JUNK)), rng.random()
        if roll < 0.2 and isinstance(parent, dict):
            del parent[last]
        elif roll < 0.4 and isinstance(parent, dict):
            parent[rng.choice(["extra", f"{last}s", last.upper(), last.lower(), last[:-1] or "k"])] = junk
        elif roll < 0.5 and isinstance(parent, list):
            parent.append(junk)
        elif roll < 0.55 and isinstance(parent, list):
            parent.append(copy.deepcopy(parent[0]))
        elif roll < 0.62 and isinstance(parent[last], str):
            text = parent[last]
            parent[last] = rng.choice([text.upper(), text.lower(), text[:-1], text + "x", text.swapcase(), text[1:]])
        else:
            parent[last] = junk
    return document


def definition_of(document):
    """The workflow definition inside a Logic App's file, whichever shape the file has."""
    if isinstance(document, dict):
        if "definition" in document:
            return document["definition"]
        if isinstance(document.get("properties"), dict) and "definition" in document["properties"]:
            return document["properties"]["definition"]
    return document


def real_case(paths_given, rng, count, definition):
    schema_path, *document_paths = paths_given.split(",")
    with open(schema_path, encoding="utf-8") as handle:
        schema_text = handle.read()
    documents = []
    for path in document_paths:
        with open(path, encoding="utf-8") as handle:
            text = handle.read()
        try:
            read = (json_text if path.endswith(".json") else yaml_reader).parse(text).documents
        except (InputError, ValueError):
            continue
        for document in read:
            document = definition_of(document) if definition else document
            for each in [document] + [broken(document, rng) for _ in range(count)]:
                try:
                    documents.append(json.dumps(each, allow_nan=False))
                except (ValueError, TypeError):  # .nan and .inf, and what JSON cannot hold
                    continue
    return schema_case(schema_text, schema_path.rsplit("/", 1)[-1], documents)


# Small things -------------------------------------------------------------------------------


def unquote_cases(rng, count):
    pieces = ["%", "%2", "%2F", "%2f", "%C3%A9", "%c3", "%A9", "%E2%82%AC", "%E2%82", "%E2", "%F0%9F%98%80", "%F0%9F%98",
              "%F0%9F", "%ED%A0%80", "%C0%80", "%E0%80%80", "%F4%90%80%80", "%FF", "%80", "%zz", "%%", "a", "/", "~0",
              "~1", "é", "€", "\U0001f600", "%41", "%7E", "%25", "%20", " ", "+", "#", "%C3", "%f5", "%f8%88%80%80%80",
              "%E1%80", "%E1", "%EF%BF%BD", "%00"]  # fmt: skip
    texts = sorted({"".join(rng.choice(pieces) for _ in range(rng.randint(0, 6))) for _ in range(count)})
    return [[text, unquote(text)] for text in texts]


def name_cases(rng, count):
    names = ["", "a", "_", "1", "a1", "a-b", "a b", "é", "aé", "_1", "__", "a\n", "\na", "\u00aa", "a\u00b7", "\u00b7",
             "\u037a", "a\u037a", "\u0e33", "a\u0e33", "\u309b", "a\u309b", "\u2118", "\u212e", "a\u0300", "\u0300",
             "\U0001d7ce", "a\U0001d7ce", "\u4e00", "a\u203f", "\u203f", "\uff9e", "a\uff9e", "\ufe70", "a\ufe70", "\u1885",
             "a\u1369", "\u1369", "a\u19da", "\u2160", "\u3007", "a\u30fb", "\u30fb", "a\uff65", "\u0660", "a\u0660"]  # fmt: skip
    # Characters this Python's Unicode (15.1) has: those newer than it are no name to it,
    # and are one to a Go that has them.
    while len(names) < count:
        char = chr(rng.choice([rng.randrange(0x80, 0x3000), rng.randrange(0x3000, 0x30000)]))
        if unicodedata.category(char) not in ("Cn", "Cs"):
            names.append(rng.choice(["", "a"]) + char)
    return [[name, name.isidentifier()] for name in names]


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--seed", type=int)
    parser.add_argument("--patterns", type=int, default=900)
    parser.add_argument("--schemas", type=int, default=260)
    parser.add_argument("--real", nargs="*", default=[])
    parser.add_argument("--broken", type=int, default=50)
    parser.add_argument("--definition", action="store_true")
    args = parser.parse_args()
    hand = args.seed is None and not args.real
    rng = random.Random(3 if args.seed is None else args.seed)
    found = {"texts": FIXED_TEXTS}
    if args.real:
        found["schemas"] = [real_case(given, rng, args.broken, args.definition) for given in args.real]
    else:
        counts = count_cases(random.Random(rng.random()), 150 if hand else args.patterns // 100, hand)
        found["patterns"] = pattern_cases(rng, args.patterns, hand) + counts
        found["schemas"] = schema_cases(rng, args.schemas, hand)
        found["unquote"] = unquote_cases(rng, 400 if hand else 20000)
        found["names"] = name_cases(rng, 400 if hand else 20000)
    json.dump(found, sys.stdout, ensure_ascii=True, separators=(",", ":"))
    sys.stdout.write("\n")


main()
