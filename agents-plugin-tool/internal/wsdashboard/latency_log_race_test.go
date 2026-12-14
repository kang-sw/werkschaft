//go:build race

package wsdashboard

// latencyRaceEnabled: the race runtime's sync.Pool drops Put items at random,
// so the zero-allocation fast-path assertion cannot hold exactly under -race.
const latencyRaceEnabled = true
