package frontendcontract

import "strings"

// Classification is intentionally receiver-conservative: browser objects are often
// untyped in classic fragments. These tables are the single policy vocabulary.
func words(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

var mutationMethods = words(`
 appendChild append prepend insertBefore insertAdjacentElement insertAdjacentHTML insertAdjacentText
 removeChild remove replaceChild replaceChildren replaceWith before after
 setAttribute setAttributeNS setAttributeNode setAttributeNodeNS removeAttribute removeAttributeNS
 removeAttributeNode toggleAttribute add toggle replace setProperty removeProperty
 scrollTo scrollBy scrollIntoView focus blur showModal show close attachShadow animate
 insertRule deleteRule replaceSync write writeln normalize
`)
var mutationProperties = words(`
 style cssText className innerHTML outerHTML textContent innerText nodeValue hidden
 scrollTop scrollLeft dataset value checked disabled selected src srcset href id title
 width height tabIndex contentEditable draggable inert open readOnly multiple required
`)
var geometryMethods = words(`
 getBoundingClientRect getClientRects getComputedStyle computedStyleMap
 elementFromPoint elementsFromPoint checkVisibility focus
`)
var geometryProperties = words(`
 scrollTop scrollLeft scrollHeight scrollWidth clientTop clientLeft clientHeight clientWidth
 offsetTop offsetLeft offsetHeight offsetWidth offsetParent innerHeight innerWidth scrollX scrollY pageXOffset pageYOffset innerText
`)

// Deferred callbacks must never be followed synchronously, even when their body
// is known. Iterator callbacks below are synchronous and must be followed.
var deferred = words(`
 wsReadPhase wsWritePhase readPhase writePhase wsPostWriteRead postWriteRead requestAnimationFrame requestIdleCallback
 setTimeout setInterval queueMicrotask then catch finally addEventListener addListener
`)
var synchronousIterators = words(`forEach map filter reduce reduceRight some every find findIndex findLast findLastIndex flatMap sort from`)
var safeBuiltins = words(`
 Boolean Number String BigInt Object Array Map Set WeakMap WeakSet Date RegExp Error TypeError
 RangeError SyntaxError URL URLSearchParams AbortController TextEncoder TextDecoder
 parseInt parseFloat isFinite isNaN encodeURI encodeURIComponent decodeURI decodeURIComponent
 atob btoa structuredClone JSON Math Intl Symbol Promise
`)

var globalGeometry = words("scrollX scrollY pageXOffset pageYOffset innerHeight innerWidth")

// Receiver proofs (receiver.go) may exempt only these mutationMethods, and only
// when the receiver provably holds the listed non-DOM kind.
var nonDOMMethodKind = map[string]string{"add": "set", "replace": "string"}
var setConstructors = words("Set WeakSet")

// String.prototype methods that return a string when the receiver is one.
var stringMethods = words(`
 replace replaceAll toLowerCase toUpperCase toLocaleLowerCase toLocaleUpperCase
 trim trimStart trimEnd padStart padEnd slice substring substr concat repeat normalize
`)
var globalObjects = words("window globalThis self")
