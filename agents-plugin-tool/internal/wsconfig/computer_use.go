package wsconfig

import (
	"fmt"
	"net/url"
	"path/filepath"
)

const (
	ComputerUsePathKey   = "computer_use.gotto_hando_path"
	ComputerUseMirrorKey = "computer_use.gotto_hando_mirror_url"
)

func init() {
	RegisterGlobalOnly(ComputerUsePathKey)
	RegisterGlobalOnly(ComputerUseMirrorKey)
	RegisterSetCheck([]string{ComputerUsePathKey, ComputerUseMirrorKey}, func(values map[string]string) error {
		for _, key := range []string{ComputerUsePathKey, ComputerUseMirrorKey} {
			if err := validateComputerUseConfig(key, values[key]); err != nil {
				return err
			}
		}
		return nil
	})
}

func validateComputerUseConfig(key, value string) error {
	if value == "" {
		return nil
	}
	if key == ComputerUsePathKey {
		if !filepath.IsAbs(value) {
			return fmt.Errorf("%s requires an absolute path", key)
		}
		return nil
	}
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%s requires an HTTPS base URL without credentials, query, or fragment", key)
	}
	return nil
}
