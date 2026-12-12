package wsdashboard

import (
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

const previewRegionModule = "preview-region-capture.mjs"

var previewRegionOnce = sync.OnceValues(func() (string, []byte) {
	body, err := generatedAssetFrom(nil, previewRegionModule)
	return hashFrontendModule("preview-region-capture", body, err)
})

func previewRegionAsset() (string, []byte) {
	name, data, _ := previewRegionAssetFor(wsdevassets.Current())
	return name, data
}
func previewRegionAssetFor(snap *wsdevassets.Snapshot) (string, []byte, error) {
	if snap.Root != nil {
		body, err := generatedAssetFor(snap, previewRegionModule)
		return liveFrontendModule("preview-region-capture", body, err)
	}
	name, data := previewRegionOnce()
	return name, data, nil
}

const captureResponderModule = "capture-responder.mjs"

var previewResponders wsdevassets.Cache[string]

func previewResponder() string {
	return previewResponderFor(wsdevassets.Current())
}

func previewResponderFor(snap *wsdevassets.Snapshot) string {
	// Missing live output stays on the classic fallback, even if an embedded
	// or previous revision of the module exists.
	body, _ := previewResponders.Load(snap, func() (string, error) {
		data, err := generatedAssetFor(snap, captureResponderModule)
		script := string(data)
		if err != nil || strings.TrimSpace(script) == "" || strings.Contains(script, "]]>") ||
			strings.Contains(script, "<!--") || strings.Contains(strings.ToLower(script), "</script") {
			return previewLineageResponder, nil
		}
		return "(function(){\n" + script + "\n})();", nil
	}, nil)
	return body
}

func previewLineageBridgeScript() string {
	return "<script>" + previewResponder() + "</script>"
}

const captureSerializationModule = "capture-serialization.mjs"

var captureSerializers wsdevassets.Cache[string]

// Only the session composer consumes this bundle. It has no camera UI, host
// capability probe, asynchronous import, or startup DOM collection.
func readWithCaptureSerializationFor(snap *wsdevassets.Snapshot, read func(string) ([]byte, error)) func(string) ([]byte, error) {
	return func(name string) ([]byte, error) {
		body, err := read(name)
		if err != nil || name != "dashboard-composer-delivery.js" {
			return body, err
		}
		codec, _ := captureSerializers.Load(snap, func() (string, error) {
			raw, err := generatedAssetFor(snap, captureSerializationModule)
			script := string(raw)
			if err != nil || strings.TrimSpace(script) == "" || strings.Contains(script, "]]>") ||
				strings.Contains(script, "<!--") || strings.Contains(strings.ToLower(script), "</script") {
				return "", nil
			}
			return "(function(){\n" + script + "\n})();\n", nil
		}, nil)
		return append([]byte(codec), body...), nil
	}
}
