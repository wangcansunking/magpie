package gateway

import "github.com/yetone/magpie/internal/awake"

// awakeState keeps WAN availability separate from Busy: an idle public tunnel
// needs the computer awake, but is not an agent request a restart would cut.
func awakeState(b Busy, wanState string) awake.State {
	hosting := wanState == "starting" || wanState == "running" || wanState == "reconnecting"
	return awake.State{Busy: b.Any() || hosting, Last: b.Last}
}
