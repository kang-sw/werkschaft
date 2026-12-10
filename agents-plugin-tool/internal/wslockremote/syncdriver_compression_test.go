package wslockremote

import (
	"fmt"
	"slices"
	"testing"
)

func TestSyncDriverWithCompression(t *testing.T) {
	all := []string{FeatureSyncV2, FeatureSyncSftp, FeatureTransferZstd, FeatureBulkMuxWindow, FeatureTarLazyHash}
	names := func(drivers []SyncDriver) []string {
		var out []string
		for _, d := range drivers {
			out = append(out, d.Name())
		}
		return out
	}
	for _, local := range []string{"", "rsync"} {
		for _, remote := range []bool{false, true} {
			for missing := -1; missing < len(all); missing++ {
				features := slices.Clone(all)
				if missing >= 0 {
					features = slices.Delete(features, missing, missing+1)
				}
				hello := Control{HasRsync: remote, Features: features}
				for _, compression := range []string{"", CompressionAuto, CompressionFastest, CompressionDefault, CompressionBetter, CompressionOff} {
					for _, preference := range []string{"", SyncDriverAuto, SyncDriverTar, SyncDriverRsync, SyncDriverSftp, SyncDriverNone, SyncDriverExternal} {
						t.Run(fmt.Sprintf("local=%s/remote=%v/missing=%d/%s/%s", local, remote, missing, compression, preference), func(t *testing.T) {
							got, err := SelectSyncDriverWithCompression(preference, hello, local, compression)
							v2 := HasFeature(features, FeatureSyncV2) && HasFeature(features, FeatureSyncSftp)
							auto := preference == "" || preference == SyncDriverAuto
							wantErr := preference == SyncDriverRsync && (local == "" || !remote) || preference == SyncDriverSftp && !v2
							if (err != nil) != wantErr {
								t.Fatalf("error=%v want error=%v", err, wantErr)
							}
							if !wantErr {
								want := []string{preference}
								if auto {
									switch {
									case missing == -1 && compression != CompressionOff:
										want = []string{SyncDriverTar}
									case !v2:
										want = []string{ChooseTransport(local, remote)}
									case local != "" && remote:
										want = []string{SyncDriverRsync, SyncDriverSftp, SyncDriverTar}
									default:
										want = []string{SyncDriverSftp, SyncDriverTar}
									}
								}
								if !slices.Equal(names(got), want) {
									t.Fatalf("drivers=%v want %v", names(got), want)
								}
							}
							if compression == CompressionAuto {
								legacy, legacyErr := SelectSyncDriver(preference, hello, local)
								if fmt.Sprint(err) != fmt.Sprint(legacyErr) || !slices.Equal(names(got), names(legacy)) {
									t.Fatalf("wrapper differs: %v/%v vs %v/%v", names(got), err, names(legacy), legacyErr)
								}
							}
						})
					}
				}
			}
		}
	}
}
