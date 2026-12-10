package awake

// HoldSystem asks the OS to prevent idle system sleep until the returned
// release is called. It requests no display flag and changes no power settings;
// a Linux desktop may apply its idle inhibitor to the display too.
// A service explicitly started by the user owns this hold separately from the
// agent-task preference used by Keep. Explicit sleep and host policy still win.
func HoldSystem() (release func(), err error) {
	return hold(false)
}
