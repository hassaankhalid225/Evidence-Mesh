// Package allowlists names the endpoint allow-list of every provider integration of this build
// (PRD FR-REC-02), by the provider name a collection records (provider.Recipe.Provider). It lets
// code that only reads packs, such as the API server, map a recorded request back to the
// documented endpoint template it was checked against, without depending on how each connector
// works.
package allowlists

import (
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/gmail"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/m365"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/slack"
)

// ByProvider returns the allow-list of the named provider ("sim", "m365", "slack", "gmail").
func ByProvider(name string) (provider.AllowList, bool) {
	switch name {
	case sim.Endpoints().Provider:
		return sim.Endpoints(), true
	case m365.Name:
		return m365.Endpoints(), true
	case slack.Name:
		return slack.Endpoints(), true
	case gmail.Name:
		return gmail.Endpoints(), true
	}
	return provider.AllowList{}, false
}
