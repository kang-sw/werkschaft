package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// permissiveLicenses is the positive allowlist of upstream grammar licenses,
// each mapped to its full text under the module's licenses/texts. Anything
// else, including an unknown, compound, or missing identifier, fails the
// build.
var permissiveLicenses = map[string]string{
	"MIT":        "MIT.txt",
	"Apache-2.0": "Apache-2.0.txt",
	"CC0-1.0":    "CC0-1.0.txt",
}

// licenseEntry mirrors one licenses/grammars.json entry. Decoding rejects
// unknown fields, so an audit format change is reviewed before it is trusted.
type licenseEntry struct {
	Name             string   `json:"name"`
	Repo             string   `json:"repo"`
	Ref              string   `json:"ref"`
	SPDX             string   `json:"spdx"`
	LicenseName      string   `json:"license_name"`
	CopyrightHolders []string `json:"copyright_holders"`
	LicenseFileURL   string   `json:"license_file_url"`
	Method           string   `json:"method"`
	Copyleft         *bool    `json:"copyleft"`
	Note             string   `json:"note"`
	RepositoryOwner  string   `json:"repository_owner"`
	NoticeFile       string   `json:"notice_file"`
	NoticeFileURL    string   `json:"notice_file_url"`
}

type licenseAudit struct {
	SchemaNote    string         `json:"$schema_note"`
	GeneratedFrom string         `json:"generated_from"`
	EntryCount    int            `json:"entry_count"`
	Entries       []licenseEntry `json:"entries"`
}

var (
	gitRefPattern     = regexp.MustCompile(`^[0-9a-f]{40}$`)
	noticeFilePattern = regexp.MustCompile(`^licenses/notices/[A-Za-z0-9_.-]+$`)
)

// auditLicenses checks the module's own license and returns the audit entry
// of every selected grammar, sorted by name, and every copyleft entry of the
// whole audit (none of which can be selected), sorted by name.
func auditLicenses(moduleDir string, selected []string) ([]licenseEntry, []licenseEntry, error) {
	if err := checkModuleLicense(moduleDir); err != nil {
		return nil, nil, err
	}
	audit, err := loadLicenseAudit(filepath.Join(moduleDir, "licenses", "grammars.json"))
	if err != nil {
		return nil, nil, err
	}
	entries, err := checkLicenses(audit, selected)
	if err != nil {
		return nil, nil, err
	}
	for _, e := range entries {
		if _, err := os.Stat(filepath.Join(moduleDir, "licenses", "texts", permissiveLicenses[e.SPDX])); err != nil {
			return nil, nil, fmt.Errorf("license text for %s (%s): %w", e.Name, e.SPDX, err)
		}
		if e.NoticeFile != "" {
			if _, err := os.Stat(filepath.Join(moduleDir, filepath.FromSlash(e.NoticeFile))); err != nil {
				return nil, nil, fmt.Errorf("notice file for %s: %w", e.Name, err)
			}
		}
	}
	var copyleft []licenseEntry
	for _, e := range audit.Entries {
		if e.Copyleft != nil && *e.Copyleft {
			copyleft = append(copyleft, e)
		}
	}
	sort.Slice(copyleft, func(i, j int) bool { return copyleft[i].Name < copyleft[j].Name })
	return entries, copyleft, nil
}

// checkModuleLicense requires the module's own LICENSE to be the MIT license.
func checkModuleLicense(moduleDir string) error {
	data, err := os.ReadFile(filepath.Join(moduleDir, "LICENSE"))
	if err != nil {
		return fmt.Errorf("module license: %w", err)
	}
	text := string(data)
	first, _, _ := strings.Cut(text, "\n")
	if strings.TrimSpace(first) != "MIT License" ||
		!strings.Contains(text, "Permission is hereby granted, free of charge, to any person obtaining a copy") ||
		!strings.Contains(text, "The above copyright notice and this permission notice shall be included in all") {
		return errors.New("module LICENSE is not the MIT License")
	}
	return nil
}

func loadLicenseAudit(path string) (*licenseAudit, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("license audit: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var audit licenseAudit
	if err := dec.Decode(&audit); err != nil {
		return nil, fmt.Errorf("license audit %s: %w", path, err)
	}
	if dec.More() {
		return nil, fmt.Errorf("license audit %s has trailing data", path)
	}
	if audit.EntryCount != len(audit.Entries) {
		return nil, fmt.Errorf("license audit lists %d entries, declares %d", len(audit.Entries), audit.EntryCount)
	}
	return &audit, nil
}

// checkLicenses fails closed: every selected grammar needs exactly one audit
// entry with an allowlisted SPDX identifier, an explicit copyleft=false, and
// pinned, HTTPS license sources.
func checkLicenses(audit *licenseAudit, selected []string) ([]licenseEntry, error) {
	byName := make(map[string]licenseEntry, len(audit.Entries))
	for _, e := range audit.Entries {
		if _, dup := byName[e.Name]; dup {
			return nil, fmt.Errorf("license audit lists %q twice", e.Name)
		}
		byName[e.Name] = e
	}
	var errs []error
	out := make([]licenseEntry, 0, len(selected))
	for _, name := range selected {
		e, ok := byName[name]
		if !ok {
			errs = append(errs, fmt.Errorf("%s: no license audit entry", name))
			continue
		}
		if err := checkLicenseEntry(e); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		out = append(out, e)
	}
	if err := errors.Join(errs...); err != nil {
		return nil, fmt.Errorf("grammar license audit failed:\n%w", err)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func checkLicenseEntry(e licenseEntry) error {
	if _, ok := permissiveLicenses[e.SPDX]; !ok {
		return fmt.Errorf("license %q is not an allowlisted permissive license", e.SPDX)
	}
	if e.Copyleft == nil || *e.Copyleft {
		return errors.New("license entry is not explicitly non-copyleft")
	}
	if strings.TrimSpace(e.LicenseName) == "" {
		return errors.New("license entry has no license name")
	}
	if !strings.HasPrefix(e.Repo, "https://github.com/") || !gitRefPattern.MatchString(e.Ref) {
		return fmt.Errorf("license entry has no pinned repository (%q @ %q)", e.Repo, e.Ref)
	}
	if !strings.HasPrefix(e.LicenseFileURL, "https://") || !strings.Contains(e.LicenseFileURL, "/"+e.Ref+"/") {
		return fmt.Errorf("license source %q is not pinned to %s", e.LicenseFileURL, e.Ref)
	}
	// Some upstream license files or manifests assert no copyright line; the
	// audit must then say so in a note rather than stay silent.
	if len(e.CopyrightHolders) == 0 && strings.TrimSpace(e.Note) == "" {
		return errors.New("license entry names no copyright holder and explains none")
	}
	for _, h := range e.CopyrightHolders {
		if strings.TrimSpace(h) == "" || strings.ContainsAny(h, "\r\n") {
			return errors.New("license entry has a blank or multi-line copyright holder")
		}
	}
	if (e.NoticeFile == "") != (e.NoticeFileURL == "") {
		return errors.New("license entry names a notice file without its source, or the reverse")
	}
	if e.NoticeFile != "" && (!noticeFilePattern.MatchString(e.NoticeFile) || !strings.HasPrefix(e.NoticeFileURL, "https://") || !strings.Contains(e.NoticeFileURL, "/"+e.Ref+"/")) {
		return fmt.Errorf("notice %q (%q) is not a pinned module notice", e.NoticeFile, e.NoticeFileURL)
	}
	return nil
}

// licenseCounts returns selected grammar counts per SPDX identifier.
func licenseCounts(entries []licenseEntry) map[string]int {
	counts := make(map[string]int)
	for _, e := range entries {
		counts[e.SPDX]++
	}
	return counts
}

// grammarHeaderPattern matches the line that opens one grammar's section in
// THIRD_PARTY_NOTICES. Upstream notices reuse "== " headings, so the grammar
// sections use a prefix no license text or notice starts a line with.
var grammarHeaderPattern = regexp.MustCompile(`(?m)^Grammar: ([a-z0-9_]+)$`)

// writeNotices renders THIRD_PARTY_NOTICES for the pack: the module license,
// a table of every selected grammar with its individual upstream license
// source, and one section per grammar with its repository, pinned commit,
// SPDX identifier, the copyright lines of the pinned audit reproduced as
// written, the audit note, the full license text, and the upstream notice the
// audit references.
func writeNotices(moduleDir string, p *pack, exclude []string) ([]byte, error) {
	moduleLicense, err := os.ReadFile(filepath.Join(moduleDir, "LICENSE"))
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	rule := func(title string) {
		fmt.Fprintf(&b, "\n%s\n%s\n\n", title, strings.Repeat("-", len(title)))
	}
	b.WriteString("THIRD_PARTY_NOTICES\n===================\n\n")
	fmt.Fprintf(&b, "Generated by scripts/grammarpack from %s %s\n", modulePath, p.version)
	b.WriteString("(LICENSE, licenses/grammars.json, licenses/texts/, licenses/notices/);\nDO NOT EDIT.\n\n")
	b.WriteString(wrapText("This file covers the grammar pack "+p.name+" and the external scanners "+
		"the code index registers for the same grammars. Each grammar blob is generated from the upstream "+
		"tree-sitter grammar repository listed below, at the pinned commit, under that repository's license. "+
		"Copyright lines are reproduced as recorded by the module's pinned license audit; where the upstream "+
		"repository asserts none, the audit note says so and no holder is named. Each grammar section carries "+
		"the full text of its license, and the upstream NOTICE file wherever the audit references one.", 76))

	rule("Summary")
	counts := licenseCounts(p.licenses)
	ids := make([]string, 0, len(counts))
	for id := range counts {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		if counts[ids[i]] != counts[ids[j]] {
			return counts[ids[i]] > counts[ids[j]]
		}
		return ids[i] < ids[j]
	})
	fmt.Fprintf(&b, "%d grammars, by SPDX identifier:\n\n", len(p.names))
	for _, id := range ids {
		fmt.Fprintf(&b, "  %4d  %s\n", counts[id], id)
	}
	if len(exclude) > 0 {
		dropped := append([]string(nil), exclude...)
		sort.Strings(dropped)
		fmt.Fprintf(&b, "\nExcluded from the upstream core100 list and absent from this pack: %s.\n", strings.Join(dropped, ", "))
	}
	scanners := make([]string, 0, len(p.scanners))
	for _, s := range p.scanners {
		scanners = append(scanners, s.name)
	}
	fmt.Fprintf(&b, "\nGrammars with a registered external scanner (%d):\n%s\n", len(scanners), wrapWords(scanners, 76))

	rule("gotreesitter module license (" + modulePath + " " + p.version + ")")
	b.WriteString(strings.TrimRight(string(moduleLicense), "\n") + "\n")

	rule("Grammars")
	b.WriteString("| grammar | SPDX | repository | commit | license source |\n")
	b.WriteString("|---|---|---|---|---|\n")
	for _, e := range p.licenses {
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", e.Name, e.SPDX, e.Repo, e.Ref, e.LicenseFileURL)
	}

	rule("Grammar notices")
	texts := make(map[string]string, len(counts))
	for id := range counts {
		text, err := os.ReadFile(filepath.Join(moduleDir, "licenses", "texts", permissiveLicenses[id]))
		if err != nil {
			return nil, err
		}
		texts[id] = strings.TrimRight(string(text), "\n")
	}
	separator := strings.Repeat("=", 76)
	for i, e := range p.licenses {
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "%s\nGrammar: %s\n%s\n\n", separator, e.Name, separator)
		fmt.Fprintf(&b, "Repository: %s\n", e.Repo)
		fmt.Fprintf(&b, "Pinned commit: %s\n", e.Ref)
		fmt.Fprintf(&b, "License: %s (%s)\n", e.SPDX, e.LicenseName)
		fmt.Fprintf(&b, "License source: %s\n", e.LicenseFileURL)
		if e.NoticeFile != "" {
			fmt.Fprintf(&b, "Upstream NOTICE: %s (reproduced below)\n", e.NoticeFileURL)
		}
		if e.Note != "" {
			fmt.Fprintf(&b, "Audit note: %s\n", e.Note)
		}
		b.WriteString("\n")
		if len(e.CopyrightHolders) == 0 {
			b.WriteString("No upstream copyright line is asserted for this grammar; see the audit note.\n")
		}
		for _, h := range e.CopyrightHolders {
			b.WriteString(h + "\n")
		}
		fmt.Fprintf(&b, "\n%s\n", texts[e.SPDX])
		if e.NoticeFile != "" {
			text, err := os.ReadFile(filepath.Join(moduleDir, filepath.FromSlash(e.NoticeFile)))
			if err != nil {
				return nil, err
			}
			fmt.Fprintf(&b, "\nUpstream NOTICE for %s (%s):\n\n%s\n", e.Name, e.NoticeFileURL, strings.TrimRight(string(text), "\n"))
		}
	}
	return []byte(b.String()), nil
}

// writeReadme renders the short README the archive carries: what the pack is
// and where it comes from, who deserves the credit, and what it leaves out.
// Every statement derives from the pack and the module's audit.
func writeReadme(p *pack, copyleft []licenseEntry) []byte {
	var b strings.Builder
	title := p.name
	fmt.Fprintf(&b, "%s\n%s\n\n", title, strings.Repeat("=", len(title)))
	b.WriteString(wrapText(fmt.Sprintf("This archive is a prebuilt mirror of %d permissively licensed tree-sitter "+
		"grammar blobs, copied unmodified from grammars/grammar_blobs/ of %s %s. The mirror's publisher "+
		"claims no authorship of the grammars or of the blobs. Credit belongs to the authors of each "+
		"upstream grammar, listed with their repositories, pinned commits, copyright lines, and licenses "+
		"in THIRD_PARTY_NOTICES, and to the gotreesitter project, whose MIT license is reproduced in LICENSE.",
		len(p.names), modulePath, p.version), 76))
	ids := sortedKeys(licenseCounts(p.licenses))
	byLicense := make(map[string][]string)
	var copyleftIDs []string
	for _, e := range copyleft {
		if byLicense[e.SPDX] == nil {
			copyleftIDs = append(copyleftIDs, e.SPDX)
		}
		byLicense[e.SPDX] = append(byLicense[e.SPDX], e.Name)
	}
	sort.Strings(copyleftIDs)
	groups := make([]string, 0, len(copyleftIDs))
	for _, id := range copyleftIDs {
		groups = append(groups, strings.Join(byLicense[id], ", ")+": "+id)
	}
	excluded := "Copyleft grammars are excluded"
	if len(groups) > 0 {
		excluded += " (" + strings.Join(groups, "; ") + ")"
	}
	excluded += ", as is every grammar under any other license."
	b.WriteString("\n" + wrapText("Every included grammar is licensed "+joinOr(ids)+" upstream. "+excluded, 76))
	b.WriteString("\nFiles:\n\n")
	fmt.Fprintf(&b, "  %-21s %d grammar blobs, byte-identical to the module's\n", "*.bin", len(p.names))
	fmt.Fprintf(&b, "  %-21s %s\n", "LICENSE", "the gotreesitter module license, verbatim")
	fmt.Fprintf(&b, "  %-21s %s\n", "THIRD_PARTY_NOTICES", "per-grammar attribution and full license texts")
	fmt.Fprintf(&b, "  %-21s %s\n", "README", "this file")
	return []byte(b.String())
}

// joinOr renders a, b, or c.
func joinOr(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	case 2:
		return items[0] + " or " + items[1]
	}
	return strings.Join(items[:len(items)-1], ", ") + ", or " + items[len(items)-1]
}

func sortedKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func wrapWords(words []string, width int) string {
	var b strings.Builder
	line := 0
	for i, w := range words {
		item := w
		if i < len(words)-1 {
			item += ","
		}
		if line > 0 && line+1+len(item) > width {
			b.WriteString("\n")
			line = 0
		}
		if line == 0 {
			b.WriteString("  ")
			line = 2
		} else {
			b.WriteString(" ")
			line++
		}
		b.WriteString(item)
		line += len(item)
	}
	return b.String()
}

// wrapText fills prose to width columns and ends it with a newline. A word
// longer than width stays whole on its own line.
func wrapText(text string, width int) string {
	var b strings.Builder
	line := 0
	for _, w := range strings.Fields(text) {
		if line > 0 && line+1+len(w) > width {
			b.WriteString("\n")
			line = 0
		}
		if line > 0 {
			b.WriteString(" ")
			line++
		}
		b.WriteString(w)
		line += len(w)
	}
	b.WriteString("\n")
	return b.String()
}
