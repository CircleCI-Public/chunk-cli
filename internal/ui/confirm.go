package ui

// ConfirmHint is what a y/n question ends with: its answers, the default in
// brackets, so enter's answer is visible.
func ConfirmHint(defaultYes bool) string {
	if defaultYes {
		return "[y]/n"
	}
	return "y/[n]"
}

// ConfirmYes reports whether key answers yes to a y/n question whose default
// is defaultYes: y says yes, enter takes the default, any other key says no.
func ConfirmYes(key string, defaultYes bool) bool {
	switch key {
	case "y":
		return true
	case "enter":
		return defaultYes
	}
	return false
}
