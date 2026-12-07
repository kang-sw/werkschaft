package main

import "github.com/kang-sw/devenv/internal/wslockremote"

func startLockRemoteCancel(address, token string) (<-chan struct{}, func(), error) {
	return wslockremote.ListenCancel(address, token)
}
