package wslock

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
)

func readStartPayload(gate io.Reader) (StartGatePayload, error) {
	var result StartGatePayload
	// One signal byte, up to 16 KiB JSON and one overflow sentinel byte.
	data, err := io.ReadAll(io.LimitReader(gate, maxStartPayload+2))
	if err != nil || len(data) == 0 || data[0] != 'G' || len(data) > maxStartPayload+1 {
		return result, errors.New("wslock: invalid or oversized supervisor start payload")
	}
	if len(data) > 1 {
		if err = json.Unmarshal(data[1:], &result); err != nil {
			return result, errors.New("wslock: malformed supervisor start payload")
		}
	}
	if result.Nice != nil && (*result.Nice < 0 || *result.Nice > 19) {
		return result, errors.New("wslock: invalid supervisor nice value")
	}
	for key, value := range result.Env {
		if key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, '\x00') || strings.EqualFold(key, startChannelEnv) {
			return result, errors.New("wslock: invalid supervisor environment")
		}
	}
	return result, nil
}

func mergeGateEnv(env []string, extra map[string]string) []string {
	for key, value := range extra {
		for i := 0; i < len(env); {
			name, _, _ := strings.Cut(env[i], "=")
			if strings.EqualFold(name, key) {
				env = append(env[:i], env[i+1:]...)
			} else {
				i++
			}
		}
		env = append(env, key+"="+value)
	}
	return env
}
