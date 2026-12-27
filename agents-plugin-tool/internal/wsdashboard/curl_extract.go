package wsdashboard

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

type curlExtractStep struct {
	key   string
	index int
	array bool
}

func curlExtractSteps(path string) ([]curlExtractStep, error) {
	invalid := func() ([]curlExtractStep, error) {
		return nil, errors.New("extract_base64_path must be a JSON dot/index path")
	}
	if path == "" || len(path) > 4096 || !utf8.ValidString(path) {
		return invalid()
	}
	var steps []curlExtractStep
	for pos := 0; pos < len(path); {
		if len(steps) >= 100 {
			return invalid()
		}
		if path[pos] == '[' {
			start := pos + 1
			pos = start
			for pos < len(path) && path[pos] >= '0' && path[pos] <= '9' {
				pos++
			}
			if pos == start || pos >= len(path) || path[pos] != ']' {
				return invalid()
			}
			index, err := strconv.Atoi(path[start:pos])
			if err != nil {
				return invalid()
			}
			steps = append(steps, curlExtractStep{index: index, array: true})
			pos++
		} else {
			start := pos
			for pos < len(path) && path[pos] != '.' && path[pos] != '[' {
				if path[pos] <= ' ' || path[pos] == ']' || path[pos] == 127 {
					return invalid()
				}
				pos++
			}
			if pos == start {
				return invalid()
			}
			steps = append(steps, curlExtractStep{key: path[start:pos]})
		}
		if pos < len(path) {
			switch path[pos] {
			case '.':
				pos++
				if pos == len(path) || path[pos] == '[' {
					return invalid()
				}
			case '[':
			default:
				return invalid()
			}
		}
	}
	return steps, nil
}

func curlExtractValue(root any, path string) (string, error) {
	steps, err := curlExtractSteps(path)
	if err != nil {
		return "", err
	}
	current := root
	for i, step := range steps {
		var child any
		var replace func()
		if step.array {
			array, ok := current.([]any)
			if !ok || step.index >= len(array) {
				return "", errors.New("extract_base64_path target is missing")
			}
			child = array[step.index]
			replace = func() { array[step.index] = "[saved to output_path]" }
		} else {
			object, ok := current.(map[string]any)
			if !ok {
				return "", errors.New("extract_base64_path target is missing")
			}
			var exists bool
			child, exists = object[step.key]
			if !exists {
				return "", errors.New("extract_base64_path target is missing")
			}
			replace = func() { object[step.key] = "[saved to output_path]" }
		}
		if i == len(steps)-1 {
			value, ok := child.(string)
			if !ok {
				return "", errors.New("extract_base64_path target must be a base64 string")
			}
			replace()
			return value, nil
		}
		current = child
	}
	return "", errors.New("extract_base64_path target is missing")
}

func curlBase64Reader(value string) (io.Reader, error) {
	if strings.HasPrefix(value, "data:") {
		comma := strings.IndexByte(value, ',')
		if comma < 0 || !strings.HasSuffix(value[:comma], ";base64") {
			return nil, errors.New("extracted data URL must use base64 encoding")
		}
		media := strings.TrimSuffix(value[len("data:"):comma], ";base64")
		if media != "" {
			if _, err := curlMediaType(media); err != nil {
				return nil, err
			}
		}
		value = value[comma+1:]
	}
	// Strict also rejects nonzero padding bits. Reading through EOF is essential:
	// decoders can produce useful bytes before reporting invalid trailing data.
	return base64.NewDecoder(base64.StdEncoding.Strict(), strings.NewReader(value)), nil
}

func curlResponseUsage(raw []byte) *CurlUsage {
	var envelope struct {
		Usage *CurlUsage `json:"usage"`
	}
	if json.Unmarshal(raw, &envelope) != nil || envelope.Usage == nil {
		return nil
	}
	u := envelope.Usage
	if u.PromptTokens == nil && u.CompletionTokens == nil && u.TotalTokens == nil && u.Cost == nil {
		return nil
	}
	return u
}

// curlUsageMasked drops usage whose numbers spell a managed secret form (a
// numeric credential echoed into a usage field); usage has no field to mask.
func curlUsageMasked(u *CurlUsage, secrets *curlSecretSet) *CurlUsage {
	if u == nil || secrets.empty() {
		return u
	}
	for _, n := range []*int64{u.PromptTokens, u.CompletionTokens, u.TotalTokens} {
		if n != nil && secrets.contains(strconv.FormatInt(*n, 10)) {
			return nil
		}
	}
	if u.Cost != nil {
		for _, format := range []byte{'f', 'g', 'e'} {
			if secrets.contains(strconv.FormatFloat(*u.Cost, format, -1, 64)) {
				return nil
			}
		}
	}
	return u
}

// Media strings may be huge, but a huge number of tiny JSON nodes expands much
// further than the wire size. Check depth and structural tokens before decoding.
func curlMediaJSONComplexity(raw []byte) error {
	depth, nodes := 0, 0
	quoted := false
	for i := 0; i < len(raw); i++ {
		b := raw[i]
		if quoted {
			if b == '\\' {
				i++
			} else if b == '"' {
				quoted = false
			}
			continue
		}
		switch b {
		case '"':
			quoted = true
			nodes++
		case '{', '[':
			depth++
			nodes++
		case '}', ']':
			depth--
		case ',', ':':
			nodes++
		}
		if depth > 100 || nodes > 262144 {
			return errors.New("media JSON exceeds the nesting or structural complexity limit")
		}
	}
	return nil
}
