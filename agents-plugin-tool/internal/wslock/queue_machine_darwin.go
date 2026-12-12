package wslock

import (
	"encoding/xml"
	"github.com/google/uuid"
	"os/exec"
	"strings"
)

func machineIdentity() string {
	// IOKit exposes this OS identity via ioreg; there is no portable Go API.
	b, err := exec.Command("/usr/sbin/ioreg", "-rd1", "-c", "IOPlatformExpertDevice", "-a").Output()
	if err != nil {
		return ""
	}
	d := xml.NewDecoder(strings.NewReader(string(b)))
	for {
		token, err := d.Token()
		if err != nil {
			return ""
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "key" {
			continue
		}
		var key string
		if d.DecodeElement(&key, &start) != nil {
			return ""
		}
		if key != "IOPlatformUUID" {
			continue
		}
		for {
			token, err = d.Token()
			if err != nil {
				return ""
			}
			if start, ok = token.(xml.StartElement); ok {
				break
			}
		}
		if start.Name.Local != "string" {
			return ""
		}
		var value string
		if d.DecodeElement(&value, &start) != nil {
			return ""
		}
		id, err := uuid.Parse(value)
		if err != nil || id == uuid.Nil {
			return ""
		}
		return id.String()
	}
}
