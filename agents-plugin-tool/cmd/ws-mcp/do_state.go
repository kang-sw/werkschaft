package main

import (
	"fmt"
	"io"
	"sync"

	"github.com/kang-sw/devenv/internal/wsdostate"
)

func newDaemonDoStates(logw io.Writer) (*wsdostate.DoStateStores, func()) {
	stores := wsdostate.NewDoStateStores(wsdostate.Options{})
	var once sync.Once
	return stores, func() {
		once.Do(func() {
			if err := stores.Close(); err != nil {
				fmt.Fprintf(logw, "dashboard: do state close: %v\n", err)
			}
		})
	}
}
