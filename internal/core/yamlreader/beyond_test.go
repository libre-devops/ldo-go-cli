package yamlreader

import (
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// What the Python's own tests leave to its limits as they stand, and what is this port's
// own: each expected message, line and column here is what the Python ldo gave for the
// same text.

// refusedAs checks that text is refused by rule, at line and column, with message.
func refusedAs(t *testing.T, text, rule string, line, column int, message string) *NotYAMLError {
	t.Helper()
	err := refused(t, text)
	if err.Rule != rule || err.Line != line || err.Column != column || err.Error() != message {
		t.Errorf("got %s at %d, %d: %s\nwant %s at %d, %d: %s", err.Rule, err.Line, err.Column, err.Error(), rule, line, column, message)
	}
	return err
}

// firstItem is the first item of the list that text holds.
func firstItem(t *testing.T, text string) any {
	t.Helper()
	items, isList := read(t, text).([]any)
	if !isList || len(items) == 0 {
		t.Fatalf("%.40q is not a list", text)
	}
	return items[0]
}

func TestAWholeNumberMayHaveAsManyDigitsAsPythonWrites(t *testing.T) {
	nines := strings.Repeat("9", maxDigits)
	if found := firstItem(t, "- "+nines+"\n"); found != json.Number(nines) {
		t.Error("4,300 digits are not read as written")
	}
	// A sign is no digit, and a zero in front is one.
	if found := firstItem(t, "- -"+nines+"\n"); found != json.Number("-"+nines) {
		t.Error("a sign counted as a digit")
	}
	const message = "a number of more than 4300 digits at line 1, column 3"
	refusedAs(t, "- "+nines+"9\n", "number", 1, 3, message)
	refusedAs(t, "- 0"+nines+"\n", "number", 1, 3, message)
	refusedAs(t, "a:\n  b: -"+strings.Repeat("0", maxDigits)+"1\n", "number", 2, 6,
		"a number of more than 4300 digits at line 2, column 6")
}

func TestOctalAndHexAreReadInAnyLengthButWrittenInDecimal(t *testing.T) {
	limit := new(big.Int).Exp(big.NewInt(10), big.NewInt(maxDigits), nil)
	last := new(big.Int).Sub(limit, big.NewInt(1))
	nines := json.Number(strings.Repeat("9", maxDigits))
	if found := firstItem(t, "- 0x"+last.Text(16)+"\n"); found != nines {
		t.Error("the largest number written in hex")
	}
	if found := firstItem(t, "- 0o"+last.Text(8)+"\n"); found != nines {
		t.Error("the largest number written in octal")
	}
	// Zeros in front add nothing to a number in octal or hex.
	if found := firstItem(t, "- 0x"+strings.Repeat("0", 5000)+"1F\n"); found != json.Number("31") {
		t.Error(found)
	}
	const message = "a number of more than 4300 digits at line 1, column 3"
	refusedAs(t, "- 0x"+limit.Text(16)+"\n", "number", 1, 3, message)
	refusedAs(t, "- 0o"+limit.Text(8)+"\n", "number", 1, 3, message)
}

func TestAKeyIsNotTypedUnlessItIsInBracketsOrBraces(t *testing.T) {
	long := strings.Repeat("9", maxDigits+1)
	document, isMap := read(t, long+": a\n").(yamltext.Ordered)
	if !isMap || len(document) != 1 || document[0].Key != long {
		t.Error("a long key in block style is not its text")
	}
	// Inside { } a key is read as a value first.
	refusedAs(t, "{"+long+": a}\n", "number", 1, 2, "a number of more than 4300 digits at line 1, column 2")
}

func TestCoreValueGivesAnErrorForANumberTooLongToWrite(t *testing.T) {
	found, err := CoreValue(strings.Repeat("9", maxDigits+1))
	if !errors.Is(err, ErrTooLong) || found != nil {
		t.Error(found, err)
	}
	cases := map[string]any{
		"0x10": json.Number("16"), "0o14": json.Number("12"), "+12": json.Number("12"), "-0": json.Number("0"),
		"1e3": 1000.0, "TRUE": true, "False": false, "~": nil, "Null": nil, "0o8": "0o8", "1_000": "1_000",
	}
	for text, want := range cases {
		if found, err := CoreValue(text); found != want || err != nil {
			t.Errorf("%s: got %v (%T), want %v", text, found, found, want)
		}
	}
	if found, _ := CoreValue(".NaN"); !math.IsNaN(found.(float64)) {
		t.Error(found)
	}
}

func TestMapsAndListsNestOnlySoDeep(t *testing.T) {
	const deepest = DepthLimit
	for _, text := range []string{
		strings.Repeat("[", deepest) + "x" + strings.Repeat("]", deepest) + "\n",
		strings.Repeat("- ", deepest) + "x\n",
		strings.Repeat("{a: ", deepest) + "1" + strings.Repeat("}", deepest) + "\n",
	} {
		if _, err := Parse(text); err != nil {
			t.Errorf("%.20q, %d deep: %v", text, deepest, err)
		}
	}
	refusedAs(t, strings.Repeat("[", deepest+1)+"x"+strings.Repeat("]", deepest+1)+"\n", "too-deep", 1, 101,
		"maps and lists nested more than 100 deep at line 1, column 101")
	refusedAs(t, strings.Repeat("- ", deepest+1)+"x\n", "too-deep", 1, 201,
		"maps and lists nested more than 100 deep at line 1, column 201")
	refusedAs(t, strings.Repeat("{a: ", deepest+1)+"1"+strings.Repeat("}", deepest+1)+"\n", "too-deep", 1, 401,
		"maps and lists nested more than 100 deep at line 1, column 401")
}

func TestABillionLaughsIsRefusedWhereItPassesTheLimit(t *testing.T) {
	var bomb strings.Builder
	bomb.WriteString("a: &a [" + strings.TrimSuffix(strings.Repeat("lol,", 9), ",") + "]\n")
	names := "abcdefghi"
	for index := 1; index < len(names); index++ {
		before, name := names[index-1:index], names[index:index+1]
		bomb.WriteString(name + ": &" + name + " [" + strings.TrimSuffix(strings.Repeat("*"+before+",", 9), ",") + "]\n")
	}
	err := refusedAs(t, bomb.String(), "alias-limit", 7, 8,
		"an alias at line 7, column 8: aliases here stand for more than 1,000,000 values")
	if err.Hint() != "this is a YAML bomb (a billion laughs), or a file far bigger than it looks" {
		t.Error(err.Hint())
	}
	if err.Detail != "an alias: aliases here stand for more than 1,000,000 values" {
		t.Error(err.Detail)
	}
}

func TestANumberIsGroupedInThrees(t *testing.T) {
	cases := map[int]string{0: "0", 10: "10", 999: "999", 1000: "1,000", 123456: "123,456", 1234567: "1,234,567", -1234: "-1,234"}
	for number, want := range cases {
		if got := grouped(number); got != want {
			t.Errorf("%d: %s", number, got)
		}
	}
}

func TestPositionsCountCharactersNotBytes(t *testing.T) {
	accented := strings.Repeat(string(rune(0xE9)), 2) // two bytes each in UTF-8
	refusedAs(t, accented+": !Ref x\n", "tag", 1, 5,
		"the tag !Ref at line 1, column 5: YAML 1.2's core schema has no such type")
	refusedAs(t, grin+": [1, *x]\n", "unknown-alias", 1, 8, "the alias *x at line 1, column 8: no &x comes before it")
	found := Scan(grin + grin + ": " + accented + "\n" + accented + ": [" + grin + ", b]\n")
	want := []Plain{
		{grin + grin, 1, 1, true}, {accented, 1, 5, false}, {accented, 2, 1, true}, {grin, 2, 6, false}, {"b", 2, 9, false},
	}
	if len(found.Plains) != len(want) {
		t.Fatalf("%+v", found.Plains)
	}
	for index := range want {
		if found.Plains[index] != want[index] {
			t.Errorf("plain %d: got %+v, want %+v", index, found.Plains[index], want[index])
		}
	}
	if line, column := found.Places.At(0, value.Path{accented, 1}, false); line != 2 || column != 9 {
		t.Errorf("%d, %d", line, column)
	}
}

func TestAByteOrderMarkAndCarriageReturnsAreNotCounted(t *testing.T) {
	refusedAs(t, BOM+"a: !Ref x\n", "tag", 1, 4, "the tag !Ref at line 1, column 4: YAML 1.2's core schema has no such type")
	refusedAs(t, "a: 1\r\nb: !Ref x\r\n", "tag", 2, 4, "the tag !Ref at line 2, column 4: YAML 1.2's core schema has no such type")
	if _, err := Parse(BOM); err == nil || err.Error() != "the input is empty" {
		t.Error(err)
	}
}

func TestPythonsReprOfAValue(t *testing.T) {
	// Each as Python 3.13 writes repr(text).
	cases := map[string]string{
		"it's":                           `"it's"`,
		`say "hi"`:                       `'say "hi"'`,
		`both ' and "`:                   `'both \' and "'`,
		`a\b`:                            `'a\\b'`,
		"tab\there\nnl\rcr":              `'tab\there\nnl\rcr'`,
		"\x00\x1b\x7f":                   `'\x00\x1b\x7f'`,
		string([]rune{0x85, 0xA0, 0xAD}): `'\x85\xa0\xad'`,
		string(rune(0xE9)):               "'" + string(rune(0xE9)) + "'",
		string([]rune{0x2028, 0xFEFF, 0xE000, 0x378}): `'` + `\u` + `2028` + `\u` + `feff` + `\u` + `e000` + `\u` + `0378'`,
		grin + string(rune(0xE0001)):                  "'" + grin + `\U000e0001'`,
		"":                                            "''",
	}
	for text, want := range cases {
		if got := repr([]rune(text)); got != want {
			t.Errorf("%q: got %s, want %s", text, got, want)
		}
	}
	err := refused(t, "!!int \"it's\"\n")
	if err.Error() != `the tag !!int on "it's" at line 1, column 7: that is not a whole number` {
		t.Error(err.Error())
	}
}

func TestASurrogateWithNoOtherHalfIsShownAsWrittenAndReadAsNoCharacter(t *testing.T) {
	// The Python keeps a lone surrogate in its text. A Go string cannot hold one, so the
	// value is U+FFFD, but the message shows it as the Python does.
	high, low := `"\`+`ud83d`, `\`+`ude00"`
	err := refused(t, "!!int "+high+"\"\n")
	if err.Error() != `the tag !!int on '\`+`ud83d' at line 1, column 7: that is not a whole number` {
		t.Error(err.Error())
	}
	if found := firstItem(t, "- "+high+low+"\n"); found != grin {
		t.Errorf("a surrogate pair is not the one character: %q", found)
	}
	if found := firstItem(t, "- "+high+"\"\n"); found != string(rune(0xFFFD)) {
		t.Errorf("%q", found)
	}
	if found := firstItem(t, "- "+high+"x"+low+"\n"); found != string([]rune{0xFFFD, 'x', 0xFFFD}) {
		t.Errorf("%q", found)
	}
}

func TestARunOfExplicitKeyMarksIsRead(t *testing.T) {
	// The Python calls itself for each ? and gives up (a RecursionError) near 990 of them.
	text := "[" + strings.Repeat("? ", 20000) + "a: b]\n"
	pair, isMap := firstItem(t, text).(yamltext.Ordered)
	if !isMap || len(pair) != 1 || pair[0].Key != "a" || pair[0].Value != "b" {
		t.Errorf("%v", pair)
	}
	refusedAs(t, "[? ? ]\n", "complex-key", 1, 4,
		"an explicit key (?) with no key at line 1, column 4: a key here is plain or quoted text on one line, as JSON's keys are text")
}

func TestPlacesGiveTheNearestPlaceForWhatIsNotThere(t *testing.T) {
	found := Scan("1: [x, y]\n2: z\n---\n- a\n")
	places := found.Places
	cases := []struct {
		document     int
		path         value.Path
		line, column int
	}{
		{0, value.Path{1}, 1, 4},         // a number names the key written as that number
		{0, value.Path{"1", -1}, 1, 8},   // counted from the end, as Python's indexes are
		{0, value.Path{"1", -3}, 1, 4},   // past the start: the list
		{0, value.Path{"1", "k"}, 1, 4},  // a key in a list: the list
		{0, value.Path{"2", "k"}, 2, 4},  // a step into text: the text
		{0, value.Path{"2", 0, 1}, 2, 4}, // and further in
		{0, value.Path{"9", "k"}, 1, 1},  // a key that is not there: its map
		{0, value.Path{1.5}, 1, 1},       // a step that is neither a key nor a number
		{0, value.Path{"1", 0, "x"}, 1, 5},
		{-1, value.Path{0}, 4, 3}, // the last document
		{-2, nil, 1, 1},
		{2, nil, 1, 1}, // no such document
		{-3, value.Path{"1"}, 1, 1},
	}
	for _, wanted := range cases {
		if line, column := places.At(wanted.document, wanted.path, false); line != wanted.line || column != wanted.column {
			t.Errorf("document %d, %v: got %d, %d, want %d, %d", wanted.document, wanted.path, line, column, wanted.line, wanted.column)
		}
	}
	// An empty map or list has nothing in it to place.
	empty := Scan("a: {}\nb: []\n").Places
	if line, column := empty.At(0, value.Path{"a", "x"}, false); line != 1 || column != 4 {
		t.Errorf("%d, %d", line, column)
	}
	if line, column := empty.At(0, value.Path{"b", 0}, true); line != 2 || column != 4 {
		t.Errorf("%d, %d", line, column)
	}
}

func TestAnAliasedMapOrListHasNoRoomToGrowIn(t *testing.T) {
	// An alias gives the very map or list its anchor names: a holder adding to its own
	// must not write where the other holder's next entry would go.
	document := read(t, "a: &m {x: 1}\nb: *m\nc: &l [1]\nd: *l\n").(yamltext.Ordered)
	first, second := document[0].Value.(yamltext.Ordered), document[1].Value.(yamltext.Ordered)
	grown := first.Set("y", json.Number("2"))
	other := second.Set("z", json.Number("3"))
	if len(grown) != 2 || grown[1].Key != "y" || other[1].Key != "z" || len(second) != 1 {
		t.Errorf("%v %v", grown, other)
	}
	list, same := document[2].Value.([]any), document[3].Value.([]any)
	if cap(list) != len(list) || &list[0] != &same[0] {
		t.Error("a list with room to grow in, or copied")
	}
}

func TestWhatIsReadIsNeverNil(t *testing.T) {
	parsed, err := Parse("a: 1\n")
	if err != nil || parsed.Notes == nil || len(parsed.Notes) != 0 {
		t.Errorf("%+v %v", parsed, err)
	}
	for _, text := range []string{"", "\x01", "# c\n", "a: [\n", "a: 1\n"} {
		found := Scan(text)
		if found.Notes == nil || found.Plains == nil || found.Documents == nil {
			t.Errorf("%q: %+v", text, found)
		}
	}
	empty := read(t, "a: {}\nb: []\n").(yamltext.Ordered)
	if held, isMap := empty[0].Value.(yamltext.Ordered); !isMap || held == nil {
		t.Error("an empty map is nil")
	}
	if held, isList := empty[1].Value.([]any); !isList || held == nil {
		t.Error("an empty list is nil")
	}
}

func TestTheErrorsAreInputErrors(t *testing.T) {
	_, err := Parse("")
	if !errs.Is(err, errs.Input) || err.Error() != "the input is empty" {
		t.Error(err)
	}
	var refusal *NotYAMLError
	if errors.As(err, &refusal) {
		t.Error("an empty input says where")
	}
	_, err = Parse("# c\n...\n")
	if !errs.Is(err, errs.Input) || err.Error() != "the input holds no document, only comments" {
		t.Error(err)
	}
	_, err = Parse("a: %x\n")
	if !errors.As(err, &refusal) || !errs.Is(err, errs.Input) || errors.Unwrap(err) != error(errs.As(err)) {
		t.Fatal(err)
	}
	if refusal.Detail != "not YAML: a value starting with %: quote it" || errs.As(err).Hint != "" {
		t.Error(refusal.Detail)
	}
}

func TestAFaultThatIsNoRefusalIsNotTakenForOne(t *testing.T) {
	// A reader with no lines to place anything on: reading it is a fault of this code's,
	// which must not come back as YAML that cannot be read.
	broken := &reader{text: []rune("a: 1")}
	defer func() {
		if recover() == nil {
			t.Error("a fault was swallowed")
		}
	}()
	_, _ = broken.documents()
}
