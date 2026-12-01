package wsledger

import "bytes"

func (l *Ledger) bindVeto() {
	l.veto = l.opts.Veto
	if l.opts.GenesisVeto == nil {
		return
	}
	domain := l.opts.GenesisVeto(bytes.Clone(l.genesis.raw))
	if domain == nil {
		return
	}
	caller := l.veto
	l.veto = domain
	if caller != nil {
		l.veto = func(ev Event, past []Event) error {
			if err := domain(ev, past); err != nil {
				return err
			}
			return caller(ev, past)
		}
	}
}
