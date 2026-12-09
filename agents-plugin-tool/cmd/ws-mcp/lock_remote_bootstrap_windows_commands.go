package main

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"strings"
	"unicode/utf16"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

func encodePowerShellCommand(script string) string {
	units := utf16.Encode([]rune(script))
	b := make([]byte, 2*len(units))
	for i, u := range units {
		binary.LittleEndian.PutUint16(b[2*i:], u)
	}
	return base64.StdEncoding.EncodeToString(b)
}
func psSingleQuote(s string) string         { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
func psEncodedCommand(script string) string { return strings.Join(psEncodedArgs(script), " ") }
func psEncodedArgs(script string) []string {
	return []string{"powershell", "-NoProfile", "-NonInteractive", "-EncodedCommand", encodePowerShellCommand(script)}
}
func formatWindowsRemoteCommand(bin string, args ...string) []string {
	all := append([]string{bin}, args...)
	safe := true
	quoted := make([]string, len(all))
	for i, s := range all {
		if s == "" {
			safe = false
		}
		for _, c := range s {
			if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.ContainsRune("._:/\\-", c)) {
				safe = false
			}
		}
		quoted[i] = psSingleQuote(s)
	}
	if safe {
		return all
	}
	return psEncodedArgs("& " + strings.Join(quoted, " ") + "; exit $LASTEXITCODE")
}
func windowsProbeCommand() string {
	return psEncodedCommand("$ErrorActionPreference = 'Stop'; $arch = $env:PROCESSOR_ARCHITEW6432; if ([string]::IsNullOrEmpty($arch)) { $arch = $env:PROCESSOR_ARCHITECTURE }; $local = $env:LOCALAPPDATA; if ([string]::IsNullOrEmpty($local)) { $local = [Environment]::GetFolderPath('LocalApplicationData') }; Write-Output ('WINDOWS_NT ' + $arch); Write-Output ('WS_LOCALAPPDATA=' + $local)")
}
func parseWindowsProbeCacheRoot(probe string) (string, error) {
	for _, line := range strings.Split(probe, "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "WS_LOCALAPPDATA="); ok {
			value = strings.TrimSpace(value)
			if value == "" || strings.Contains(value, "%") {
				return "", fmt.Errorf("invalid Windows cache root")
			}
			if err := wslockremote.ValidateHostAbsPath(value); err != nil {
				return "", fmt.Errorf("invalid Windows cache root: %w", err)
			}
			return value, nil
		}
	}
	return "", fmt.Errorf("Windows probe omitted WS_LOCALAPPDATA")
}
func windowsBootstrapCachePaths(cacheRoot, ver string) (dir, target string) {
	dir = strings.TrimRight(cacheRoot, "/\\") + "\\werkschaft\\ws-mcp\\" + ver
	return dir, dir + "\\ws-mcp.exe"
}
func windowsBootstrapMkdir(dir string) string {
	return psEncodedCommand("$ErrorActionPreference = 'Stop'; [System.IO.Directory]::CreateDirectory(" + psSingleQuote(dir) + ") | Out-Null")
}
func windowsBootstrapHash(temp string) string {
	return psEncodedCommand("$ErrorActionPreference = 'Stop'; (Get-FileHash -Algorithm SHA256 -LiteralPath " + psSingleQuote(temp) + ").Hash.ToLowerInvariant()")
}
func windowsBootstrapInstall(temp, target string) string {
	return psEncodedCommand("$ErrorActionPreference = 'Stop'; Move-Item -Force -LiteralPath " + psSingleQuote(temp) + " -Destination " + psSingleQuote(target))
}
func windowsBootstrapCleanup(temp string) string {
	return psEncodedCommand("$ErrorActionPreference = 'Stop'; Remove-Item -Force -LiteralPath " + psSingleQuote(temp) + " -ErrorAction SilentlyContinue")
}
