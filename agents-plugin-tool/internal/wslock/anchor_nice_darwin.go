//go:build darwin

package wslock

func anchorSignedNice(raw int) int { return int(int32(raw)) }
