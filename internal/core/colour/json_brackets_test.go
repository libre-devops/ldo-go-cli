package colour

import "testing"

// What the Python ldo's colour.json_text writes for {"a": [1, {}]}: each bracket bold, in
// the colour of how deeply it nests.
func TestJSONBracketsAreBoldAsThePythonsAre(t *testing.T) {
	on := true
	Use(&on)
	t.Cleanup(func() { Use(nil) })
	want := "\x1b[38;5;196m\x1b[1m{\x1b[0m\n  \x1b[38;5;75m\x1b[1m\"a\"\x1b[0m: \x1b[38;5;208m\x1b[1m[\x1b[0m\n    " +
		"\x1b[38;5;215m1\x1b[0m,\n    \x1b[38;5;226m\x1b[1m{\x1b[0m\x1b[38;5;226m\x1b[1m}\x1b[0m\n  " +
		"\x1b[38;5;208m\x1b[1m]\x1b[0m\n\x1b[38;5;196m\x1b[1m}\x1b[0m"
	if got := JSON("{\n  \"a\": [\n    1,\n    {}\n  ]\n}"); got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}
