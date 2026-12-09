//go:build !windows && !linux

package wslock

func readUsage(peers []usagePeer, readings []UsageReading) {
	for i := range peers {
		readings[i].Unavailable = UsageUnsupported
	}
}
