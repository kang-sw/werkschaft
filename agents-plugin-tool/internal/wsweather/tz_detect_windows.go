//go:build windows

package wsweather

import "golang.org/x/sys/windows/registry"

func detectOSTimezone() string {
	k, e := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\TimeZoneInformation`, registry.QUERY_VALUE)
	if e != nil {
		return ""
	}
	defer k.Close()
	v, _, e := k.GetStringValue("TimeZoneKeyName")
	if e != nil {
		return ""
	}
	z, _ := WindowsTimeZoneToIANA(v)
	return z
}
