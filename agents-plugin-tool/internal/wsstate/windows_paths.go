package wsstate

import "strings"

// LocalDrivePath removes a Windows device prefix only for an ASCII drive.
// Non-drive namespaces (including UNC and volumes) retain their spelling.
func LocalDrivePath(p string) string {
	if len(p) < 6 || !pathSeparator(p[0]) || !pathSeparator(p[1]) || (p[2] != '?' && p[2] != '.') || !pathSeparator(p[3]) {
		return p
	}
	d := p[4]
	if ((d >= 'A' && d <= 'Z') || (d >= 'a' && d <= 'z')) && p[5] == ':' && (len(p) == 6 || pathSeparator(p[6])) {
		return p[4:]
	}
	return p
}

func pathSeparator(c byte) bool { return c == '/' || c == '\\' }

// PresentPath exposes ordinary short drive paths using Win32 spelling.
// Ambiguous names keep extended semantics; this function performs no I/O.
func PresentPath(p string) string {
	plain := LocalDrivePath(p)
	if plain == p || p[2] != '?' || len(p) >= 240 || len(plain) < 3 || strings.ContainsAny(plain[2:], ":\x00") {
		return p
	}
	for _, part := range strings.FieldsFunc(plain[3:], func(c rune) bool { return c == '/' || c == '\\' }) {
		if strings.IndexFunc(part, func(c rune) bool { return c < 32 || strings.ContainsRune(`<>:"|?*`, c) }) >= 0 || part == "." || part == ".." || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return p
		}
		name := strings.ToUpper(strings.TrimRight(strings.SplitN(part, ".", 2)[0], " "))
		if name == "CON" || name == "PRN" || name == "AUX" || name == "NUL" ||
			(len(name) == 4 && (name[:3] == "COM" || name[:3] == "LPT") && name[3] >= '1' && name[3] <= '9') {
			return p
		}
	}
	return plain
}
