//go:build linux

package wslock

func anchorSignedNice(raw int) int { return linuxRawPriorityToNice(raw) }
