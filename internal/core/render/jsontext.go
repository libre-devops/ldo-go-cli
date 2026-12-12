package render

import "fmt"

// EmitJSONText writes text to stdout where Emit would write records for -o json: JSON a
// command laid out itself (in colour already, if it is to be), for records that hold a
// document's own values, which encoding/json would not write as the document has them. It
// warns as Emit does when --sort or --unique was given, as they arrange rows, not JSON.
func (c *Console) EmitJSONText(text string) {
	c.jsonIsNotArranged()
	fmt.Fprintln(c.Out, text)
}
