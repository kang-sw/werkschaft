package wsdashboard

import "time"

func (d *Daemon) loadSessionRetention() {
	d.registryRetention = RegistryRetention
	if d.config != nil && d.config.LoadSessionRetention != nil {
		if retention := d.config.LoadSessionRetention(); retention > 0 {
			d.registryRetention = retention
		}
	}
}

func (d *Daemon) sessionRetention() time.Duration {
	if d.registryRetention > 0 {
		return d.registryRetention
	}
	return RegistryRetention
}
