package interpreter

func init() {
	// Only the native OnWrite execution edge may inject a scoped positive view.
	deny := func([]any, string, int) (any, error) { return false, nil }
	builtins["поленазначеносервером"] = deny
	builtins["serverassignedfield"] = deny
	// A real form event or the matching object hook supplies the signed origin.
	builtins["формасоздалатекущийобъект"] = deny
	builtins["managedformcreatedrecord"] = deny
	// Only the matching object hook can defer a form reply until commit.
	builtins["сообщитьвответепослезаписи"] = deny
}
