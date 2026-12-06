package wsdashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	// companionStateMachineFile is the canonical script name Studio and the
	// agent author; a pack may reference another flat .js name read-only.
	companionStateMachineFile = "state-machine.js"
	companionStateMachineExt  = ".js"
	// companionStateMachineCap mirrors SCRIPT_MAX_BYTES in the frontend spine.
	companionStateMachineCap = 64 << 10
	companionStateMachineKey = "state-machine"
)

var companionStateMachineName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}\.js$`)

// companionStateMachineInfo is the pack catalog's view of the script. Missing
// marks a referenced script absent on disk (a fork made by an older binary);
// Error is a non-fatal diagnostic. Neither refuses the pack. Error with
// Bytes > 0 means the last-good script is still served and the stage still
// runs it; Error with Bytes == 0 means no script is served.
type companionStateMachineInfo struct {
	Inherited bool   `json:"inherited,omitempty"`
	Path      string `json:"path"`
	Bytes     int    `json:"bytes"`
	Missing   bool   `json:"missing,omitempty"`
	Error     string `json:"error,omitempty"`
}

func validCompanionStateMachineFile(name string) bool {
	return companionStateMachineName.MatchString(name) && !strings.Contains(name, "..") && !companionReservedName(name)
}

// validateCompanionStateMachineScript is the only check the daemon runs on a
// script: size, UTF-8 and no NUL. The script itself runs only in the browser
// sandbox; there is no Go JavaScript runtime.
func validateCompanionStateMachineScript(data []byte) error {
	switch {
	case len(data) > companionStateMachineCap:
		return fmt.Errorf("the script exceeds the %s limit", companionByteSize(companionStateMachineCap))
	case !utf8.Valid(data):
		return errors.New("the script must be UTF-8 text")
	case bytes.IndexByte(data, 0) >= 0:
		return errors.New("the script must not contain NUL bytes")
	}
	return nil
}

// companionLoadedStateMachine classifies one script read during a load.
func companionLoadedStateMachine(name string, data []byte, err error) *companionStateMachineInfo {
	info := &companionStateMachineInfo{Path: name}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		info.Missing = true
	case errors.Is(err, errCompanionFileLimit):
		info.Error = fmt.Sprintf("the script exceeds the %s limit", companionByteSize(companionStateMachineCap))
	case err != nil:
		info.Error = err.Error()
	default:
		if err := validateCompanionStateMachineScript(data); err != nil {
			info.Error = err.Error()
		} else {
			info.Bytes = len(data)
		}
	}
	return info
}

// usable reports whether a freshly read disk copy may replace the served
// script. A load that is not usable keeps any last-good bytes served.
func (i *companionStateMachineInfo) usable() bool {
	return i != nil && !i.Missing && i.Error == ""
}

// syncCompanionStateMachine aligns a rebuilt pack's script info and assets
// with the manifest's stateMachine name. pack.info.StateMachine holds the
// previous view on entry; a writer that replaced the script clears it first.
// The assets map is shared with the previous pack, so it is cloned before a
// stale script is dropped.
func syncCompanionStateMachine(pack *companionPack, name string) {
	prev := pack.info.StateMachine
	for asset := range pack.assets {
		if strings.HasSuffix(asset, companionStateMachineExt) && asset != name {
			pack.assets = companionCloneAssets(pack.assets)
			delete(pack.assets, asset)
		}
	}
	if name == "" {
		pack.info.StateMachine = nil
		return
	}
	next := &companionStateMachineInfo{Path: name, Missing: true}
	if data, ok := pack.assets[name]; ok {
		next = &companionStateMachineInfo{Path: name, Bytes: len(data)}
		if prev != nil && prev.Path == name {
			// A last-good script stays served while the disk copy is broken.
			next.Error = prev.Error
		}
	} else if prev != nil && prev.Path == name {
		copied := *prev
		next = &copied
	}
	pack.info.StateMachine = next
}

func companionCloneAssets(assets map[string][]byte) map[string][]byte {
	out := make(map[string][]byte, len(assets)+1)
	for name, data := range assets {
		out[name] = data
	}
	return out
}

// companionEnsureReservedProps adds "props": [] only when the key is absent.
// A v0.54.0+ binary treats any props key as authored, so an older install
// never replaces a script-bearing local pack it cannot otherwise recognize.
func companionEnsureReservedProps(obj *companionOrderedObject) {
	if _, ok := obj.values["props"]; !ok {
		obj.set("props", json.RawMessage("[]"))
	}
}

// companionSetCanonicalStateMachine points pack.json at state-machine.js and
// adds the reserved props guard when absent.
func companionSetCanonicalStateMachine(obj *companionOrderedObject) {
	name, _ := json.Marshal(companionStateMachineFile)
	if !bytes.Equal(obj.values["stateMachine"], name) {
		obj.set("stateMachine", name)
	}
	companionEnsureReservedProps(obj)
}

// diskHasCompanionAuthored is swapIn's last on-disk check before replacing a
// pack: v2 clips always block, and a state-machine.js blocks only a local
// (forked) pack, so an upstream update that ships a script still applies.
func (s *CompanionPackStore) diskHasCompanionAuthored(target string) (bool, error) {
	if authored, err := s.diskHasCompanionV2Clips(target); authored || err != nil {
		return authored, err
	}
	s.fsop("open")
	pack, err := openCompanionDirAt(nil, target)
	if err != nil {
		return false, err
	}
	defer pack.Close()
	s.fsop("open")
	script, err := openCompanionPackEntry(pack, companionStateMachineFile, false)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	// Any other open failure (a symlink, a directory) counts as present.
	if err == nil {
		_ = script.Close()
	}
	s.fsop("read")
	origin := readCompanionSidecar(openCompanionPackEntry, pack)
	return origin != nil && origin.Kind == "local", nil
}

// companionStudioScript is the outcome of one Notify script observation.
type companionStudioScript struct {
	publish bool
	err     string
}

// observeCompanionStudioScript folds the agent's state-machine.js into the
// Notify rebuild base. Only the canonical name is authored: a pack whose
// stateMachine names another file is left alone. A broken disk copy keeps the
// last good script served and reports the static error; an event is due only
// when the bytes, the manifest reference, or the error changed.
func (s *CompanionPackStore) observeCompanionStudioScript(dir *os.File, base *companionPack, obj *companionOrderedObject) companionStudioScript {
	raw, referenced := obj.values["stateMachine"]
	if referenced {
		var name string
		if json.Unmarshal(raw, &name) != nil || name != companionStateMachineFile {
			return companionStudioScript{}
		}
	}
	prevInfo := base.info.StateMachine
	prevErr := ""
	if prevInfo != nil && prevInfo.Path == companionStateMachineFile {
		prevErr = prevInfo.Error
	}
	s.fsop("open")
	data, _, err := readCompanionLocalFileMode(openCompanionPackEntry, dir, companionStateMachineFile, companionStateMachineCap)
	if errors.Is(err, fs.ErrNotExist) && !referenced {
		return companionStudioScript{}
	}
	if err == nil {
		err = validateCompanionStateMachineScript(data)
	}
	if err != nil {
		msg := companionStateMachineFile + ": " + companionLoadedStateMachine(companionStateMachineFile, nil, err).Error
		if errors.Is(err, fs.ErrNotExist) {
			msg = companionStateMachineFile + " is missing"
		}
		if referenced {
			kept := companionStateMachineInfo{Path: companionStateMachineFile, Error: msg}
			if last, ok := base.assets[companionStateMachineFile]; ok {
				kept.Bytes = len(last)
			} else {
				kept.Missing = true
			}
			base.info.StateMachine = &kept
		}
		return companionStudioScript{publish: msg != prevErr, err: msg}
	}
	last, had := base.assets[companionStateMachineFile]
	changed := !had || !bytes.Equal(last, data)
	if changed {
		base.assets = companionCloneAssets(base.assets)
		base.assets[companionStateMachineFile] = data
	}
	base.info.StateMachine = nil
	companionSetCanonicalStateMachine(obj)
	return companionStudioScript{publish: changed || !referenced || prevErr != ""}
}

// publishCompanionStudioScript emits the Notify outcome for state-machine.js.
func (d *Daemon) publishCompanionStudioScript(id, rev string, script companionStudioScript) error {
	event := companionStudioEvent{
		PackID: id, Key: companionStateMachineKey, Path: companionStateMachineFile, ETag: rev, Source: "agent", Error: script.err,
	}
	if script.err != "" {
		d.publishCompanionStudio(companionStudioSMError, event)
		return errors.New(script.err)
	}
	d.publishCompanionStudio(companionStudioSMUpdated, event)
	return nil
}
