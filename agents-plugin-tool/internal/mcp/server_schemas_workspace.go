package mcp

func execFSWebTools() []map[string]any {
	return generatedToolDefsByNames("exec.spawn", "exec.shell", "exec.run", "exec.locked", "exec.stop", "exec.tail", "exec.list", "exec.write", "fs.read", "fs.grep", "fs.list", "fs.glob", "code.symbols", "fs.edit", "fs.write", "web.fetch", "web.research", "exec.status", "exec.result", "exec.abort", "exec.raw.tail", "exec.raw.read", "exec.raw.grep", "fs.pipe")
}

// The exec.shell argument families. The schema declares their union at the
// top level, since a top-level oneOf is not accepted by every harness's tool
// schema reader; the argument precheck (execShellFamily) enforces one family
// per call.
var (
	execShellLegacyOnly = []string{"command", "working_dir", "shell"}
	execShellNewOnly    = []string{"cmd", "cwd", "async", "stdin_open", "max_bytes", "profile", "lane", "timeout_sec"}
)
