package configpath

// system is what a file is checked against: nothing here, since the config file is in a folder
// that Windows keeps to your account.
type system struct{}

var thisSystem system

func (system) requireMine(string, string) error { return nil }
