package werk

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wscred"
)

const maxToolImageBytes = 10 << 20

// Match the ws/do collector's bounds across the entire pending model request,
// including results of concurrently running calls and separate ws/do calls.
const maxPendingToolImages = 4
const maxPendingToolImageBytes = 12 << 20

func supportedToolImage(mime string) bool {
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	return false
}

// Count decoded bytes without allocating another multi-MiB buffer. MCP uses
// padded base64; malformed payloads are left to the provider's image validator.
func (img ToolImage) bytes() int {
	n := base64.StdEncoding.DecodedLen(len(img.Data))
	if strings.HasSuffix(img.Data, "==") {
		n -= 2
	} else if strings.HasSuffix(img.Data, "=") {
		n--
	}
	return max(n, 0)
}

func (img ToolImage) placeholder() string {
	return fmt.Sprintf("[image: %s, %d bytes, not retained in history]", img.MIMEType, img.bytes())
}

func (img ToolImage) fallback(reason string) string {
	return fmt.Sprintf("[image result not forwarded: %s, %d bytes — %s]", img.MIMEType, img.bytes(), reason)
}

func appendImageNote(text, note string) string {
	if text == "" {
		return note
	}
	return text + "\n" + note
}

// OpenAI and OpenRouter document content arrays in function_call_output:
// https://developers.openai.com/api/reference/resources/responses/methods/create
// https://github.com/OpenRouterTeam/docs/blob/main/api_reference/responses/tool-calling.mdx
// Local Ollama/vLLM compatibility endpoints have no established image tool-result
// contract. Individual hosted models can still decline images; request handles
// that refusal once, without retaining the payload or retrying a tool call.
func (a *Agent) toolImageRefusal(img ToolImage) string {
	provider, dialect := a.effectiveProvider()
	if dialect != "" || (provider != wscred.ProviderOpenAI && provider != wscred.ProviderOpenRouter) {
		return "this model route does not accept image tool results"
	}
	if img.bytes() > maxToolImageBytes {
		return "the image exceeds the 10 MiB tool image limit"
	}
	// OpenRouter can select Bedrock for Anthropic models. Its documented
	// per-image ceiling is 5 MB of base64, below the outer decoded-byte cap:
	// https://platform.claude.com/docs/en/build-with-claude/vision
	// Use decimal MB conservatively, since Werk does not pin upstream routing.
	a.mu.Lock()
	model := a.model
	a.mu.Unlock()
	if provider == wscred.ProviderOpenRouter && strings.HasPrefix(model, "anthropic/") && len(img.Data) > 5_000_000 {
		return "the image exceeds the Anthropic/Bedrock provider limit of 5 MB base64 (5000000 encoded bytes)"
	}
	return ""
}

// appendToolResult keeps the canonical transcript and its type-1 append-only
// journal text-only. Only the outgoing request projection receives the data URL;
// audit lines, projection hooks, durable recovery, and compaction never see it.
func (a *Agent) appendToolResult(callID, text string, images []ToolImage) string {
	history, wireText := text, text
	var accepted []ToolImage
	for _, img := range images {
		history = appendImageNote(history, img.placeholder())
		reason := a.toolImageRefusal(img)
		if reason == "" && !a.reserveToolImage(img) {
			reason = "the pending request image budget of 4 images / 12 MiB decoded was exceeded"
		}
		if reason != "" {
			note := img.fallback(reason)
			history = appendImageNote(history, note)
			wireText = appendImageNote(wireText, note)
			continue
		}
		accepted = append(accepted, img)
	}
	if len(accepted) > 0 {
		parts := []map[string]string{{"type": "input_text", "text": wireText}}
		for _, img := range accepted {
			parts = append(parts, map[string]string{"type": "input_image", "image_url": "data:" + img.MIMEType + ";base64," + img.Data})
		}
		raw, _ := json.Marshal(map[string]any{"type": "function_call_output", "call_id": callID, "output": parts})
		a.mu.Lock()
		if a.toolImages == nil {
			a.toolImages = make(map[string]json.RawMessage)
		}
		a.toolImages[callID] = raw
		a.mu.Unlock()
	}
	a.append(functionOutputItem(callID, history))
	return history
}

// Reserve before building data URLs or serializing payloads. Reservation order
// decides admission; slow tools cannot displace images already admitted by a
// faster tool. The counters include images whose serialization is in progress.
func (a *Agent) reserveToolImage(img ToolImage) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	size := img.bytes()
	if a.toolImageCount >= maxPendingToolImages || size > maxPendingToolImageBytes-a.toolImageBytes {
		return false
	}
	a.toolImageCount++
	a.toolImageBytes += size
	return true
}

func (a *Agent) projectToolImages(req *Request) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.toolImages) == 0 {
		return false
	}
	req.Input = append([]json.RawMessage(nil), req.Input...)
	sent := false
	for i, raw := range req.Input {
		var item struct {
			Type   string `json:"type"`
			CallID string `json:"call_id"`
		}
		if json.Unmarshal(raw, &item) == nil && item.Type == "function_call_output" {
			if image, ok := a.toolImages[item.CallID]; ok {
				req.Input[i] = image
				sent = true
			}
		}
	}
	return sent
}

func (a *Agent) dropToolImages() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.dropToolImagesLocked()
}

func (a *Agent) dropToolImagesLocked() {
	a.toolImages = nil
	a.toolImageBytes, a.toolImageCount = 0, 0
}

func (a *Agent) rejectToolImages(err error) bool {
	var h *HTTPError
	if !errors.As(err, &h) || (h.Status != 400 && h.Status != 413 && h.Status != 415 && h.Status != 422) {
		return false
	}
	detail := strings.ToLower(h.Code + " " + h.Message)
	// A gateway can refuse an image-bearing request's size with an empty or
	// generic 413 body. Agent.request already guards this path with sentImages.
	if h.Status != 413 && !strings.Contains(detail, "image") && !(strings.Contains(detail, "unsupported") && strings.Contains(detail, "content")) {
		return false
	}
	// Error bodies can echo the image data. Name the status and a bounded,
	// identifier-only error code, never copy the provider's arbitrary prose.
	code := h.Code
	if code == "" || len(code) > 64 || strings.ContainsAny(code, ":/=+ \n\r\t") {
		code = "invalid image content"
	}
	note := fmt.Sprintf("[image result not forwarded: provider rejected image content (HTTP %d, %s)]", h.Status, code)
	a.mu.Lock()
	defer a.mu.Unlock()
	for i, raw := range a.transcript {
		var item struct {
			Type   string `json:"type"`
			CallID string `json:"call_id"`
			Output string `json:"output"`
		}
		if json.Unmarshal(raw, &item) == nil && item.Type == "function_call_output" && a.toolImages[item.CallID] != nil {
			a.transcript[i] = functionOutputItem(item.CallID, appendImageNote(item.Output, note))
		}
	}
	a.dropToolImagesLocked()
	return true
}
