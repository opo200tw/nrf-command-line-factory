package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"regexp/syntax"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// projectFileName is the project profile inside each project folder.
	projectFileName = "project.json"
	// projectFileLimit caps how much of a project profile is read.
	projectFileLimit = 64 << 10
	// projectSchema is the only project profile schema this build understands.
	projectSchema = 1
	// projectNameMaxRunes bounds the display name, counted in runes.
	projectNameMaxRunes    = 40
	sideRulesMax           = 8
	sidePatternMaxBytes    = 64
	versionPatternsMax     = 4
	versionPatternMaxBytes = 200
	// Go 1.27.1 on an Apple M3 Max, one FindSubmatchIndex over 16 MiB of 0x00 or
	// 'a': 229 instructions ((?s) chain of .{32}) took 19.6 s, 69 took 5.9 s, and
	// even 6 took 0.43 s. No cap that still admits a 200-byte literal pattern keeps
	// the worst case under 0.5 s; versionDetectTimeout bounds the wait instead.
	versionPatternMaxInsts = 256
)

// projectIDPattern is what a project folder name (the project id) must match.
var projectIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// project is one firmware project loaded from its project profile. The zero
// value is the implicit default project used when no profile is loaded.
type project struct {
	id       string
	name     string
	side     []sideRule
	version  []*regexp.Regexp
	eraseAll bool
	identity *identitySpec
}

const (
	eraseRanges = "ranges"
	eraseAll    = "all"
)

// projectFile is the on-disk project profile. A profile with any other
// top-level key is rejected: a misspelled side, or one this build does not know,
// would otherwise load the project with no side protection.
type projectFile struct {
	Schema   int             `json:"schema"`
	Name     string          `json:"name"`
	Side     json.RawMessage `json:"side"`
	Version  json.RawMessage `json:"version"`
	Erase    json.RawMessage `json:"erase"`
	Identity json.RawMessage `json:"identity"`
}

type versionFile struct {
	Patterns []string `json:"patterns"`
}

type sideFile struct {
	Rules []sideRuleFile `json:"rules"`
}

type sideRuleFile struct {
	Type    string `json:"type"`
	Address string `json:"address"`
	Left    string `json:"left"`
	Right   string `json:"right"`
}

// loadProjects reads every <root>/<id>/project.json. Folders without a profile
// are skipped silently; invalid ones are skipped with one warning each. The
// profiles are untrusted external files: they are only parsed, never used to
// build commands or paths. A missing or unreadable root yields no projects.
func loadProjects(root string) (projects []project, warnings []string) {
	if root == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, nil
	}
	for _, entry := range entries {
		id := entry.Name()
		// Symlinks are never followed, whether they point at a folder or not.
		if entry.Type()&fs.ModeSymlink != 0 {
			warnings = append(warnings, projectWarning(displayProjectID(id), "資料夾是連結（符號連結或 junction），已略過"))
			continue
		}
		if !entry.IsDir() {
			continue
		}
		p, warning, ok := loadProject(filepath.Join(root, id), id)
		if warning != "" {
			warnings = append(warnings, warning)
		}
		if ok {
			projects = append(projects, p)
		}
	}
	sort.Slice(projects, func(i, j int) bool { return projects[i].id < projects[j].id })
	return projects, warnings
}

// loadProject reads one project folder. It returns ok=false with an empty
// warning when the folder has no project profile at all.
func loadProject(dir, id string) (project, string, bool) {
	path := filepath.Join(dir, projectFileName)
	// Lstat so a symlinked project.json is reported, not followed.
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return project{}, "", false
	}
	if !projectIDPattern.MatchString(id) {
		return project{}, projectWarning(displayProjectID(id), "資料夾名稱不合規定"), false
	}
	if err != nil {
		return project{}, projectWarning(id, "無法讀取 "+projectFileName), false
	}
	if !info.Mode().IsRegular() {
		return project{}, projectWarning(id, projectFileName+" 不是一般檔案"), false
	}

	file, err := os.Open(path)
	if err != nil {
		return project{}, projectWarning(id, "無法讀取 "+projectFileName), false
	}
	data, err := io.ReadAll(io.LimitReader(file, projectFileLimit+1))
	_ = file.Close()
	if err != nil {
		return project{}, projectWarning(id, "無法讀取 "+projectFileName), false
	}
	if len(data) > projectFileLimit {
		return project{}, projectWarning(id, projectFileName+" 超過 64 KiB"), false
	}
	// Notepad and Windows PowerShell 5.1 save UTF-8 with a BOM.
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})

	var profile projectFile
	if err := json.Unmarshal(data, &profile); err != nil {
		return project{}, projectWarning(id, projectFileName+" 不是有效的 JSON"), false
	}
	if profile.Schema != projectSchema {
		return project{}, projectWarning(id, "不支援的 schema（必須為 1）"), false
	}
	if ok, duplicate := onlyKnownProjectKeys(data); !ok {
		if duplicate {
			return project{}, projectWarning(id, "含有重複的欄位"), false
		}
		return project{}, projectWarning(id, "含有未知的欄位"), false
	}
	if nestedDuplicateKey(data) {
		return project{}, projectWarning(id, "含有重複的欄位"), false
	}
	name := strings.TrimSpace(profile.Name)
	if n := utf8.RuneCountInString(name); n < 1 || n > projectNameMaxRunes {
		return project{}, projectWarning(id, "name 必須是 1 到 40 個字元"), false
	}
	if strings.IndexFunc(name, isHiddenNameRune) >= 0 {
		return project{}, projectWarning(id, "name 不可包含控制字元或不可見的格式字元"), false
	}
	rules, reason := parseSideRules(profile.Side)
	if reason != "" {
		return project{}, projectWarning(id, reason), false
	}
	patterns, ok := parseVersionPatterns(profile.Version)
	if !ok {
		return project{}, projectWarning(id, "version 規則不合規定"), false
	}
	all, ok := parseErasePolicy(profile.Erase)
	if !ok {
		return project{}, projectWarning(id, "erase 只能是 ranges 或 all"), false
	}
	spec, reason := parseIdentity(profile.Identity, len(rules) > 0)
	if reason != "" {
		return project{}, projectWarning(id, reason), false
	}
	return project{id: id, name: name, side: rules, version: patterns, eraseAll: all, identity: spec}, "", true
}

func parseErasePolicy(raw json.RawMessage) (all, ok bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return false, true
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return false, false
	}
	switch value {
	case eraseRanges:
		return false, true
	case eraseAll:
		return true, true
	}
	return false, false
}

// parseVersionPatterns returns nil for an absent or null version; ok is false
// when version is present but invalid, so the project must not load at all.
func parseVersionPatterns(raw json.RawMessage) ([]*regexp.Regexp, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, true
	}
	var version versionFile
	if err := json.Unmarshal(raw, &version); err != nil {
		return nil, false
	}
	if len(version.Patterns) < 1 || len(version.Patterns) > versionPatternsMax {
		return nil, false
	}
	patterns := make([]*regexp.Regexp, 0, len(version.Patterns))
	for _, source := range version.Patterns {
		if len(source) < 1 || len(source) > versionPatternMaxBytes {
			return nil, false
		}
		if !versionPatternBounded(source) {
			return nil, false
		}
		pattern, err := regexp.Compile(source)
		if err != nil || pattern.NumSubexp() != 1 {
			return nil, false
		}
		patterns = append(patterns, pattern)
	}
	return patterns, true
}

// versionPatternBounded counts instructions with the same pipeline as
// regexp.Compile, which does not expose its program.
func versionPatternBounded(source string) bool {
	re, err := syntax.Parse(source, syntax.Perl)
	if err != nil {
		return false
	}
	prog, err := syntax.Compile(re.Simplify())
	return err == nil && len(prog.Inst) <= versionPatternMaxInsts
}

// encoding/json matches field names by Unicode case folding and keeps the last
// match, which would let a second "Rules" silently replace the side rules, so
// keys are compared the same way.
func nestedDuplicateKey(data []byte) bool {
	type frame struct {
		object  bool
		keys    []string
		wantKey bool
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	var stack []frame
	for {
		tok, err := dec.Token()
		if err != nil {
			return false
		}
		if delim, ok := tok.(json.Delim); ok {
			switch delim {
			case '{':
				stack = append(stack, frame{object: true, wantKey: true})
				continue
			case '[':
				stack = append(stack, frame{})
				continue
			}
			stack = stack[:len(stack)-1]
		} else if key, ok := tok.(string); ok && len(stack) > 0 && stack[len(stack)-1].wantKey {
			top := &stack[len(stack)-1]
			for _, seen := range top.keys {
				if strings.EqualFold(seen, key) {
					return true
				}
			}
			top.keys = append(top.keys, key)
			top.wantKey = false
			continue
		}
		if len(stack) > 0 && stack[len(stack)-1].object {
			stack[len(stack)-1].wantKey = true
		}
	}
}

// onlyKnownProjectKeys compares keys exactly; encoding/json matches field names
// case-insensitively, so a stray "Side" would otherwise pass as known. It also
// rejects a repeated key, which encoding/json resolves silently to the last
// value and so could replace or switch off the side rules.
func onlyKnownProjectKeys(data []byte) (ok, duplicate bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return false, false
	}
	seen := make(map[string]bool)
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return false, false
		}
		key, isKey := tok.(string)
		if !isKey {
			return false, false
		}
		switch key {
		case "schema", "name", "side", "version", "erase", "identity":
		default:
			return false, false
		}
		if seen[key] {
			return false, true
		}
		seen[key] = true
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return false, false
		}
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return false, false
	}
	return true, false
}

const (
	sideRulesInvalid = "side 規則不合規定"
	sideAddressBad   = "side 規則的 address 必須是 0x 開頭、32 位元以內的十六進位"
)

// reason is non-empty when side is present but invalid, so the project must
// not load at all.
func parseSideRules(raw json.RawMessage) ([]sideRule, string) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, ""
	}
	var side sideFile
	if err := json.Unmarshal(raw, &side); err != nil {
		return nil, sideRulesInvalid
	}
	if len(side.Rules) < 1 || len(side.Rules) > sideRulesMax {
		return nil, sideRulesInvalid
	}
	rules := make([]sideRule, 0, len(side.Rules))
	for _, file := range side.Rules {
		rule := sideRule{kind: file.Type}
		var leftOK, rightOK bool
		switch file.Type {
		case sideRuleBytes:
			address, ok := parseSideAddress(file.Address)
			if !ok {
				return nil, sideAddressBad
			}
			rule.address = address
			rule.left, leftOK = decodeSideHex(file.Left)
			rule.right, rightOK = decodeSideHex(file.Right)
		case sideRuleText:
			rule.left, leftOK = decodeSideText(file.Left)
			rule.right, rightOK = decodeSideText(file.Right)
		default:
			return nil, sideRulesInvalid
		}
		if !leftOK || !rightOK {
			return nil, sideRulesInvalid
		}
		if rule.kind == sideRuleBytes && (bytes.HasPrefix(rule.left, rule.right) || bytes.HasPrefix(rule.right, rule.left)) {
			return nil, sideRulesInvalid
		}
		if rule.kind == sideRuleText && (bytes.Contains(rule.left, rule.right) || bytes.Contains(rule.right, rule.left)) {
			return nil, sideRulesInvalid
		}
		rules = append(rules, rule)
	}
	return rules, ""
}

// Base 0 would read a zero-padded address as octal and accept underscores, so
// only an explicit 0x/0X hex string is allowed.
func parseSideAddress(s string) (uint32, bool) {
	digits, found := strings.CutPrefix(s, "0x")
	if !found {
		digits, found = strings.CutPrefix(s, "0X")
	}
	if !found {
		return 0, false
	}
	address, err := strconv.ParseUint(digits, 16, 32)
	if err != nil {
		return 0, false
	}
	return uint32(address), true
}

func decodeSideHex(s string) ([]byte, bool) {
	b, err := hex.DecodeString(s)
	if err != nil || len(b) < 1 || len(b) > sidePatternMaxBytes {
		return nil, false
	}
	return b, true
}

// decodeSideText maps each code point to one byte, so \u0000 to ÿ in the
// JSON string can spell any byte.
func decodeSideText(s string) ([]byte, bool) {
	b := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 0xFF {
			return nil, false
		}
		b = append(b, byte(r))
	}
	if len(b) < 1 || len(b) > sidePatternMaxBytes {
		return nil, false
	}
	return b, true
}

// isHiddenNameRune reports control characters and Unicode format characters
// (Cf, such as bidi overrides and zero-width spaces) that a name must not hold.
func isHiddenNameRune(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
}

// displayProjectID returns the folder name as shown in warnings. The name is
// untrusted; one that breaks the id rules is quoted so control characters stay
// inert.
func displayProjectID(id string) string {
	if projectIDPattern.MatchString(id) {
		return id
	}
	return fmt.Sprintf("%q", id)
}

func projectWarning(id, reason string) string {
	return "專案 " + id + "：" + reason
}

// resolveProjectsDir picks the project root: the -projects flag when set,
// otherwise sample/ next to the executable, then sample/ one level up. The
// working directory is deliberately not searched. "" means no project root.
func resolveProjectsDir(flagValue string) string {
	exeDir := ""
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	return projectsDirFrom(flagValue, exeDir)
}

// A project root may keep a template project.json at its top level, so that
// file only means "single project folder" when nothing was loaded.
func projectsFlagWarning(flagValue string, loaded int) string {
	dir := strings.TrimSpace(flagValue)
	if dir == "" {
		return ""
	}
	info, err := os.Stat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "-projects 指定的路徑不存在：要給專案根目錄（放各專案資料夾的上層目錄）"
	case err != nil:
		return "-projects 指定的路徑無法讀取：要給專案根目錄（放各專案資料夾的上層目錄）"
	case !info.IsDir():
		return "-projects 指定的路徑不是目錄：要給專案根目錄（放各專案資料夾的上層目錄）"
	}
	if loaded > 0 {
		return ""
	}
	if _, err := os.Lstat(filepath.Join(dir, projectFileName)); err == nil {
		return "-projects 指定的是單一專案的資料夾：要給它的上層目錄（專案根目錄）"
	}
	return ""
}

// projectsDirFrom is resolveProjectsDir with the executable directory given,
// so the search order can be tested without moving the test binary.
func projectsDirFrom(flagValue, exeDir string) string {
	if value := strings.TrimSpace(flagValue); value != "" {
		return value
	}
	if exeDir == "" {
		return ""
	}
	for _, dir := range []string{
		filepath.Join(exeDir, "sample"),
		filepath.Join(exeDir, "..", "sample"),
	} {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return dir
		}
	}
	return ""
}
