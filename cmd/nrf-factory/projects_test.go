package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp/syntax"
	"runtime"
	"strings"
	"testing"
)

// writeProject creates root/id/project.json with the given content.
func writeProject(t *testing.T, root, id, content string) {
	t.Helper()
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, projectFileName), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadProjectsSortsAndIgnoresFoldersWithoutProfile(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, "zeta-board", `{"schema":1,"name":"  Zeta 測試板  "}`)
	writeProject(t, root, "alpha_1.0", `{"schema":1,"name":"Alpha"}`)
	if err := os.Mkdir(filepath.Join(root, "no-profile"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "stray.json"), []byte(`{"schema":1,"name":"x"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	projects, warnings := loadProjects(root)
	want := []project{{id: "alpha_1.0", name: "Alpha"}, {id: "zeta-board", name: "Zeta 測試板"}}
	if !reflect.DeepEqual(projects, want) {
		t.Fatalf("projects = %+v, want %+v", projects, want)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings = %q, want none", warnings)
	}
}

func TestLoadProjectsWarnsAndSkipsInvalidProfiles(t *testing.T) {
	cases := []struct {
		id      string
		content string
		reason  string
	}{
		{"bad-json", `{"schema":1,"name":`, "不是有效的 JSON"},
		{"bad-schema", `{"schema":2,"name":"Two"}`, "schema"},
		{"no-schema", `{"name":"None"}`, "schema"},
		{"empty-name", `{"schema":1,"name":"   "}`, "name"},
		{"long-name", `{"schema":1,"name":"` + strings.Repeat("名", 41) + `"}`, "name"},
		{"wrong-type", `{"schema":"1","name":"Typed"}`, "不是有效的 JSON"},
		{"control-name", `{"schema":1,"name":"a\u0007b"}`, "name"},
		{"too-big", `{"schema":1,"name":"Big","pad":"` + strings.Repeat("x", projectFileLimit) + `"}`, "64 KiB"},
		{"-leading-dash", `{"schema":1,"name":"Dash"}`, "資料夾名稱"},
		{strings.Repeat("a", 65), `{"schema":1,"name":"Long id"}`, "資料夾名稱"},
		{"future-field", `{"schema":1,"name":"Future","future":{"x":[1,2]}}`, "含有未知的欄位"},
		{"misspelled-side", `{"schema":1,"name":"Typo","sides":{"rules":[{"type":"text","left":"L","right":"R"}]}}`, "含有未知的欄位"},
		{"capital-side", `{"schema":1,"name":"Caps","side":{"rules":[{"type":"text","left":"L","right":"R"}]},"Side":null}`, "含有未知的欄位"},
		{"dup-side-null", `{"schema":1,"name":"DupNull","side":{"rules":[{"type":"text","left":"L","right":"R"}]},"side":null}`, "含有重複的欄位"},
		{"dup-side-rule", `{"schema":1,"name":"DupRule","side":{"rules":[{"type":"text","left":"L","right":"R"}]},"side":{"rules":[{"type":"text","left":"LEFT","right":"RIGHT"}]}}`, "含有重複的欄位"},
		{"dup-name", `{"schema":1,"name":"First","name":"Second"}`, "含有重複的欄位"},
		{"dup-rules", `{"schema":1,"name":"DupRules","side":{"rules":[{"type":"text","left":"L","right":"R"}],"rules":[{"type":"text","left":"LEFT","right":"RIGHT"}]}}`, "含有重複的欄位"},
		{"dup-rules-case", `{"schema":1,"name":"DupCase","side":{"rules":[{"type":"text","left":"L","right":"R"}],"Rules":[{"type":"text","left":"LEFT","right":"RIGHT"}]}}`, "含有重複的欄位"},
		{"dup-rules-fold", `{"schema":1,"name":"DupFold","side":{"rules":[{"type":"text","left":"L","right":"R"}],"rule` + "ſ" + `":[{"type":"text","left":"LEFT","right":"RIGHT"}]}}`, "含有重複的欄位"},
		{"dup-rule-field", `{"schema":1,"name":"DupField","side":{"rules":[{"type":"text","left":"L","left":"LEFT","right":"R"}]}}`, "含有重複的欄位"},
		{"dup-patterns", `{"schema":1,"name":"DupPatterns","version":{"patterns":["v(1)"],"patterns":["v(2)"]}}`, "含有重複的欄位"},
	}

	root := t.TempDir()
	writeProject(t, root, "good", `{"schema":1,"name":"Good"}`)
	for _, c := range cases {
		writeProject(t, root, c.id, c.content)
	}

	projects, warnings := loadProjects(root)
	if want := []project{{id: "good", name: "Good"}}; !reflect.DeepEqual(projects, want) {
		t.Fatalf("projects = %+v, want %+v", projects, want)
	}
	if len(warnings) != len(cases) {
		t.Fatalf("got %d warnings, want %d: %q", len(warnings), len(cases), warnings)
	}
	for _, c := range cases {
		found := false
		for _, warning := range warnings {
			if strings.HasPrefix(warning, "專案 ") && strings.Contains(warning, c.id) && strings.Contains(warning, c.reason) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("no warning for %q containing %q in %q", c.id, c.reason, warnings)
		}
	}
	for _, warning := range warnings {
		if strings.Contains(warning, "xxxxxxxx") || strings.Contains(warning, "Typed") || strings.Contains(warning, "Two") {
			t.Errorf("warning leaks file content: %q", warning)
		}
	}
}

func TestLoadProjectsRejectsFormatCharactersInName(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, "good", `{"schema":1,"name":"Good"}`)
	writeProject(t, root, "bidi-name", `{"schema":1,"name":"ab‮cd"}`)
	writeProject(t, root, "zwsp-name", `{"schema":1,"name":"ab​cd"}`)

	projects, warnings := loadProjects(root)
	if want := []project{{id: "good", name: "Good"}}; !reflect.DeepEqual(projects, want) {
		t.Fatalf("projects = %+v, want %+v", projects, want)
	}
	if len(warnings) != 2 {
		t.Fatalf("warnings = %q, want 2", warnings)
	}
	for _, id := range []string{"bidi-name", "zwsp-name"} {
		want := projectWarning(id, "name 不可包含控制字元或不可見的格式字元")
		found := false
		for _, warning := range warnings {
			if warning == want {
				found = true
			}
		}
		if !found {
			t.Errorf("no warning %q in %q", want, warnings)
		}
	}
}

func TestLoadProjectsSkipsSymlinkedProfile(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	target := filepath.Join(outside, "elsewhere.json")
	if err := os.WriteFile(target, []byte(`{"schema":1,"name":"SECRET-TARGET-NAME"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "linked-profile")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, projectFileName)); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	writeProject(t, root, "good", `{"schema":1,"name":"Good"}`)

	projects, warnings := loadProjects(root)
	if want := []project{{id: "good", name: "Good"}}; !reflect.DeepEqual(projects, want) {
		t.Fatalf("projects = %+v, want %+v", projects, want)
	}
	want := projectWarning("linked-profile", projectFileName+" 不是一般檔案")
	if !reflect.DeepEqual(warnings, []string{want}) {
		t.Fatalf("warnings = %q, want %q", warnings, want)
	}
	for _, warning := range warnings {
		if strings.Contains(warning, "SECRET-TARGET-NAME") || strings.Contains(warning, "elsewhere") || strings.Contains(warning, outside) {
			t.Errorf("warning leaks the link target: %q", warning)
		}
	}
}

func TestLoadProjectsSkipsSymlinkedFolder(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeProject(t, outside, "real-folder", `{"schema":1,"name":"Linked"}`)
	if err := os.Symlink(filepath.Join(outside, "real-folder"), filepath.Join(root, "linked-folder")); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	writeProject(t, root, "good", `{"schema":1,"name":"Good"}`)

	projects, warnings := loadProjects(root)
	if want := []project{{id: "good", name: "Good"}}; !reflect.DeepEqual(projects, want) {
		t.Fatalf("projects = %+v, want %+v", projects, want)
	}
	want := projectWarning("linked-folder", "資料夾是連結（符號連結或 junction），已略過")
	if !reflect.DeepEqual(warnings, []string{want}) {
		t.Fatalf("warnings = %q, want %q", warnings, want)
	}
}

func TestLoadProjectsNameLengthCountsRunes(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, "forty", `{"schema":1,"name":"`+strings.Repeat("名", 40)+`"}`)
	projects, warnings := loadProjects(root)
	if len(projects) != 1 || len(warnings) != 0 {
		t.Fatalf("projects = %+v, warnings = %q", projects, warnings)
	}
}

func TestLoadProjectsSideRules(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, "with-side", `{"schema":1,"name":"Side","side":{"rules":[
		{"type":"text","left":"SIDE=L\u0000","right":"SIDE=Rÿ"},
		{"type":"bytes","address":"0x1000","left":"4c","right":"52AA"},
		{"type":"bytes","address":"0X1000","left":"00","right":"01"},
		{"type":"bytes","address":"0x00ffFFfF","left":"02","right":"03"}]}}`)
	writeProject(t, root, "null-side", `{"schema":1,"name":"Null","side":null}`)
	writeProject(t, root, "no-side", `{"schema":1,"name":"None"}`)

	projects, warnings := loadProjects(root)
	if len(warnings) != 0 {
		t.Fatalf("warnings = %q", warnings)
	}
	want := []project{
		{id: "no-side", name: "None"},
		{id: "null-side", name: "Null"},
		{id: "with-side", name: "Side", side: []sideRule{
			{kind: sideRuleText, left: []byte("SIDE=L\x00"), right: []byte("SIDE=R\xff")},
			{kind: sideRuleBytes, address: 0x1000, left: []byte{0x4C}, right: []byte{0x52, 0xAA}},
			{kind: sideRuleBytes, address: 0x1000, left: []byte{0x00}, right: []byte{0x01}},
			{kind: sideRuleBytes, address: 0xFFFFFF, left: []byte{0x02}, right: []byte{0x03}},
		}},
	}
	if !reflect.DeepEqual(projects, want) {
		t.Fatalf("projects = %+v, want %+v", projects, want)
	}
}

func TestLoadProjectsRejectsInvalidSideRules(t *testing.T) {
	rule := `{"type":"bytes","address":"0x10","left":"01","right":"02"}`
	cases := map[string]string{
		"unknown-type":  `{"rules":[{"type":"regex","left":"a","right":"b"}]}`,
		"empty-rules":   `{"rules":[]}`,
		"no-rules":      `{}`,
		"too-many":      `{"rules":[` + strings.TrimSuffix(strings.Repeat(rule+",", 9), ",") + `]}`,
		"bad-hex":       `{"rules":[{"type":"bytes","address":"0x10","left":"0G","right":"02"}]}`,
		"odd-hex":       `{"rules":[{"type":"bytes","address":"0x10","left":"012","right":"02"}]}`,
		"empty-hex":     `{"rules":[{"type":"bytes","address":"0x10","left":"","right":"02"}]}`,
		"long-hex":      `{"rules":[{"type":"bytes","address":"0x10","left":"` + strings.Repeat("00", 65) + `","right":"02"}]}`,
		"same-bytes":    `{"rules":[{"type":"bytes","address":"0x10","left":"0a","right":"0A"}]}`,
		"same-text":     `{"rules":[{"type":"text","left":"X","right":"X"}]}`,
		"wide-text":     `{"rules":[{"type":"text","left":"Ā","right":"R"}]}`,
		"cjk-text":      `{"rules":[{"type":"text","left":"左","right":"R"}]}`,
		"long-text":     `{"rules":[{"type":"text","left":"` + strings.Repeat("a", 65) + `","right":"R"}]}`,
		"empty-text":    `{"rules":[{"type":"text","left":"","right":"R"}]}`,
		"bad-address":   `{"rules":[{"type":"bytes","address":"0xZZ","left":"01","right":"02"}]}`,
		"big-address":   `{"rules":[{"type":"bytes","address":"0x100000000","left":"01","right":"02"}]}`,
		"no-address":    `{"rules":[{"type":"bytes","left":"01","right":"02"}]}`,
		"number-addr":   `{"rules":[{"type":"bytes","address":16,"left":"01","right":"02"}]}`,
		"decimal-addr":  `{"rules":[{"type":"bytes","address":"4096","left":"01","right":"02"}]}`,
		"padded-addr":   `{"rules":[{"type":"bytes","address":"010","left":"01","right":"02"}]}`,
		"bare-0x":       `{"rules":[{"type":"bytes","address":"0x","left":"01","right":"02"}]}`,
		"bare-upper-0x": `{"rules":[{"type":"bytes","address":"0X","left":"01","right":"02"}]}`,
		"0x-garbage":    `{"rules":[{"type":"bytes","address":"0x10G","left":"01","right":"02"}]}`,
		"0x-underscore": `{"rules":[{"type":"bytes","address":"0x1_000","left":"01","right":"02"}]}`,
		"0x-sign":       `{"rules":[{"type":"bytes","address":"0x+10","left":"01","right":"02"}]}`,
		"0x-spaced":     `{"rules":[{"type":"bytes","address":" 0x10","left":"01","right":"02"}]}`,
		"0o-octal":      `{"rules":[{"type":"bytes","address":"0o10","left":"01","right":"02"}]}`,
		"side-string":   `"L"`,
		"rules-object":  `{"rules":{"type":"text"}}`,
		"second-broken": `{"rules":[` + rule + `,{"type":"text","left":"a","right":"a"}]}`,
		"bytes-prefix":  `{"rules":[{"type":"bytes","address":"0x10","left":"4c","right":"4c52"}]}`,
		"bytes-prefix2": `{"rules":[{"type":"bytes","address":"0x10","left":"4C5200","right":"4c52"}]}`,
		"text-contains": `{"rules":[{"type":"text","left":"SIDE=L","right":"XSIDE=LX"}]}`,
		"text-inside":   `{"rules":[{"type":"text","left":"ABSIDE","right":"SIDE"}]}`,
	}

	root := t.TempDir()
	eight := strings.TrimSuffix(strings.Repeat(rule+",", sideRulesMax), ",")
	writeProject(t, root, "good", `{"schema":1,"name":"Good","side":{"rules":[`+eight+`]}}`)
	for id, side := range cases {
		writeProject(t, root, id, `{"schema":1,"name":"N","side":`+side+`}`)
	}

	projects, warnings := loadProjects(root)
	if len(projects) != 1 || projects[0].id != "good" || len(projects[0].side) != sideRulesMax {
		t.Fatalf("projects = %+v", projects)
	}
	if len(warnings) != len(cases) {
		t.Fatalf("got %d warnings, want %d: %q", len(warnings), len(cases), warnings)
	}
	badAddress := map[string]bool{
		"bad-address": true, "big-address": true, "no-address": true, "decimal-addr": true,
		"padded-addr": true, "bare-0x": true, "bare-upper-0x": true, "0x-garbage": true,
		"0x-underscore": true, "0x-sign": true, "0x-spaced": true, "0o-octal": true,
	}
	for id := range cases {
		want := projectWarning(id, "side 規則不合規定")
		if badAddress[id] {
			want = projectWarning(id, "side 規則的 address 必須是 0x 開頭、32 位元以內的十六進位")
		}
		found := false
		for _, warning := range warnings {
			if warning == want {
				found = true
			}
		}
		if !found {
			t.Errorf("no warning %q in %q", want, warnings)
		}
	}
}

func TestLoadProjectsVersionPatterns(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, "with-version", `{"schema":1,"name":"Version","version":{"patterns":[
		"FWVER=([0-9.]+)",
		"APPV:(?P<v>[^;]+);",
		"(?:BUILD)-([A-Z])",
		"`+strings.Repeat("a", versionPatternMaxBytes-3)+`(b)"]}}`)
	writeProject(t, root, "null-version", `{"schema":1,"name":"Null","version":null}`)
	writeProject(t, root, "no-version", `{"schema":1,"name":"None"}`)

	projects, warnings := loadProjects(root)
	if len(warnings) != 0 {
		t.Fatalf("warnings = %q", warnings)
	}
	if len(projects) != 3 {
		t.Fatalf("projects = %+v", projects)
	}
	for _, p := range projects[:2] {
		if p.version != nil {
			t.Errorf("%s: version = %v, want nil", p.id, p.version)
		}
	}
	got := []string{}
	for _, pattern := range projects[2].version {
		got = append(got, pattern.String())
	}
	want := []string{"FWVER=([0-9.]+)", "APPV:(?P<v>[^;]+);", "(?:BUILD)-([A-Z])", strings.Repeat("a", versionPatternMaxBytes-3) + "(b)"}
	if projects[2].id != "with-version" || !reflect.DeepEqual(got, want) {
		t.Fatalf("version patterns = %q, want %q", got, want)
	}
}

func instsChain(n int) string {
	source := "(?s)(" + strings.Repeat(".{32}", 7) + ")"
	for {
		re, err := syntax.Parse(source, syntax.Perl)
		if err != nil {
			panic(err)
		}
		prog, err := syntax.Compile(re.Simplify())
		if err != nil {
			panic(err)
		}
		if len(prog.Inst) >= n {
			return source
		}
		source += "Z"
	}
}

func TestLoadProjectsAcceptsBoundedVersionPatterns(t *testing.T) {
	atLimit := instsChain(versionPatternMaxInsts)
	re, _ := syntax.Parse(atLimit, syntax.Perl)
	if prog, _ := syntax.Compile(re.Simplify()); len(prog.Inst) != versionPatternMaxInsts {
		t.Fatalf("fixture has %d instructions, want %d", len(prog.Inst), versionPatternMaxInsts)
	}
	multibyte := strings.Repeat("版", 65) + "(b)aa"
	if len(multibyte) != versionPatternMaxBytes {
		t.Fatalf("multibyte fixture is %d bytes", len(multibyte))
	}
	sources := []string{atLimit, "(a{32})", "(a{3,})x*y+z?", multibyte}
	root := t.TempDir()
	quoted, err := json.Marshal(sources)
	if err != nil {
		t.Fatal(err)
	}
	writeProject(t, root, "bounded", `{"schema":1,"name":"Bounded","version":{"patterns":`+string(quoted)+`}}`)

	projects, warnings := loadProjects(root)
	if len(warnings) != 0 || len(projects) != 1 {
		t.Fatalf("projects = %+v, warnings = %q", projects, warnings)
	}
	got := []string{}
	for _, pattern := range projects[0].version {
		got = append(got, pattern.String())
	}
	if !reflect.DeepEqual(got, sources) {
		t.Fatalf("version patterns = %q, want %q", got, sources)
	}
}

func TestLoadProjectsAcceptsCountedRepeatsWithinInstructionLimit(t *testing.T) {
	sources := []string{"([0-9.]{1,40})", "(a{33})", "(a{1,33})", "(a{33,})", "((?:a{2}){33})"}
	root := t.TempDir()
	for i, source := range sources {
		quoted, err := json.Marshal([]string{source})
		if err != nil {
			t.Fatal(err)
		}
		writeProject(t, root, "counted-"+string(rune('a'+i)), `{"schema":1,"name":"Counted","version":{"patterns":`+string(quoted)+`}}`)
	}

	projects, warnings := loadProjects(root)
	if len(warnings) != 0 || len(projects) != len(sources) {
		t.Fatalf("projects = %+v, warnings = %q", projects, warnings)
	}
	for i, p := range projects {
		if len(p.version) != 1 || p.version[0].String() != sources[i] {
			t.Errorf("%s: version = %v, want %q", p.id, p.version, sources[i])
		}
	}
}

func TestLoadProjectsRejectsInvalidVersion(t *testing.T) {
	cases := map[string]string{
		"empty-patterns": `{"patterns":[]}`,
		"no-patterns":    `{}`,
		"too-many":       `{"patterns":["a(1)","a(2)","a(3)","a(4)","a(5)"]}`,
		"bad-regexp":     `{"patterns":["FWVER=([0-9]+"]}`,
		"no-group":       `{"patterns":["FWVER=[0-9.]+"]}`,
		"two-groups":     `{"patterns":["FWVER=([0-9]+)\\.([0-9]+)"]}`,
		"too-long":       `{"patterns":["` + strings.Repeat("a", versionPatternMaxBytes-2) + `(b)"]}`,
		"too-long-bytes": `{"patterns":["` + strings.Repeat("版", 66) + `(b)"]}`,
		"too-many-insts": `{"patterns":["` + instsChain(versionPatternMaxInsts+1) + `"]}`,
		"wide-repeats":   `{"patterns":["([0-9]{1,100}[a-z]{1,100})"]}`,
		"empty-pattern":  `{"patterns":[""]}`,
		"second-broken":  `{"patterns":["FWVER=([0-9.]+)","APPV"]}`,
		"version-string": `"FWVER=(.*)"`,
		"pattern-number": `{"patterns":[1]}`,
	}

	root := t.TempDir()
	writeProject(t, root, "good", `{"schema":1,"name":"Good","version":{"patterns":["a(1)","a(2)","a(3)","a(4)"]}}`)
	for id, version := range cases {
		writeProject(t, root, id, `{"schema":1,"name":"N","version":`+version+`}`)
	}

	projects, warnings := loadProjects(root)
	if len(projects) != 1 || projects[0].id != "good" || len(projects[0].version) != versionPatternsMax {
		t.Fatalf("projects = %+v", projects)
	}
	if len(warnings) != len(cases) {
		t.Fatalf("got %d warnings, want %d: %q", len(warnings), len(cases), warnings)
	}
	for id := range cases {
		want := projectWarning(id, "version 規則不合規定")
		found := false
		for _, warning := range warnings {
			if warning == want {
				found = true
			}
		}
		if !found {
			t.Errorf("no warning %q in %q", want, warnings)
		}
	}
}

func TestLoadProjectsErasePolicy(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, "erase-all", `{"schema":1,"name":"All","erase":"all"}`)
	writeProject(t, root, "erase-ranges", `{"schema":1,"name":"Ranges","erase":"ranges"}`)
	writeProject(t, root, "no-erase", `{"schema":1,"name":"None"}`)
	writeProject(t, root, "null-erase", `{"schema":1,"name":"Null","erase":null}`)

	projects, warnings := loadProjects(root)
	if len(warnings) != 0 {
		t.Fatalf("warnings = %q", warnings)
	}
	want := []project{
		{id: "erase-all", name: "All", eraseAll: true},
		{id: "erase-ranges", name: "Ranges"},
		{id: "no-erase", name: "None"},
		{id: "null-erase", name: "Null"},
	}
	if !reflect.DeepEqual(projects, want) {
		t.Fatalf("projects = %+v, want %+v", projects, want)
	}
}

func TestLoadProjectsRejectsInvalidErase(t *testing.T) {
	cases := map[string]string{
		"upper-all":    `"ALL"`,
		"title-ranges": `"Ranges"`,
		"empty":        `""`,
		"spaced":       `" all"`,
		"unknown":      `"chip"`,
		"number":       `1`,
		"boolean":      `true`,
		"array":        `["all"]`,
		"object":       `{"mode":"all"}`,
		"nrfutil-args": `"all --serial-number 1"`,
	}

	root := t.TempDir()
	writeProject(t, root, "good", `{"schema":1,"name":"Good","erase":"all"}`)
	for id, erase := range cases {
		writeProject(t, root, id, `{"schema":1,"name":"N","erase":`+erase+`}`)
	}

	projects, warnings := loadProjects(root)
	if want := []project{{id: "good", name: "Good", eraseAll: true}}; !reflect.DeepEqual(projects, want) {
		t.Fatalf("projects = %+v, want %+v", projects, want)
	}
	if len(warnings) != len(cases) {
		t.Fatalf("got %d warnings, want %d: %q", len(warnings), len(cases), warnings)
	}
	for id := range cases {
		want := projectWarning(id, "erase 只能是 ranges 或 all")
		found := false
		for _, warning := range warnings {
			if warning == want {
				found = true
			}
		}
		if !found {
			t.Errorf("no warning %q in %q", want, warnings)
		}
	}
}

func TestLoadProjectsAcceptsUTF8BOM(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, "bom", "\xEF\xBB\xBF"+`{"schema":1,"name":"BOM","side":{"rules":[{"type":"text","left":"SIDE=L","right":"SIDE=R"}]}}`)
	projects, warnings := loadProjects(root)
	if len(warnings) != 0 || len(projects) != 1 || projects[0].name != "BOM" || len(projects[0].side) != 1 {
		t.Fatalf("projects = %+v, warnings = %q", projects, warnings)
	}
}

func TestLoadProjectsExampleProfile(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "examples", "project.example.json"))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	writeProject(t, root, "example", string(data))
	projects, warnings := loadProjects(root)
	if len(warnings) != 0 || len(projects) != 1 || len(projects[0].side) != 2 {
		t.Fatalf("projects = %+v, warnings = %q", projects, warnings)
	}
}

func TestLoadProjectsMissingRoot(t *testing.T) {
	for _, root := range []string{"", filepath.Join(t.TempDir(), "absent")} {
		projects, warnings := loadProjects(root)
		if len(projects) != 0 || len(warnings) != 0 {
			t.Fatalf("root %q: projects = %+v, warnings = %q", root, projects, warnings)
		}
	}
}

func TestResolveProjectsDir(t *testing.T) {
	if got := resolveProjectsDir("/some/explicit/dir"); got != "/some/explicit/dir" {
		t.Fatalf("explicit flag = %q", got)
	}

	base := t.TempDir()
	exeDir := filepath.Join(base, "bin")
	if err := os.Mkdir(exeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := projectsDirFrom("", exeDir); got != "" {
		t.Fatalf("no sample dir: got %q, want empty", got)
	}

	parentSample := filepath.Join(base, "sample")
	if err := os.Mkdir(parentSample, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := projectsDirFrom("", exeDir); got != parentSample {
		t.Fatalf("parent sample: got %q, want %q", got, parentSample)
	}

	exeSample := filepath.Join(exeDir, "sample")
	if err := os.Mkdir(exeSample, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := projectsDirFrom("", exeDir); got != exeSample {
		t.Fatalf("exe sample: got %q, want %q", got, exeSample)
	}
	if got := projectsDirFrom("  ", exeDir); got != exeSample {
		t.Fatalf("blank flag: got %q, want %q", got, exeSample)
	}
	if got := projectsDirFrom("explicit", exeDir); got != "explicit" {
		t.Fatalf("flag wins: got %q", got)
	}
}

func TestProjectsFlagWarning(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, "demo", `{"schema":1,"name":"Demo"}`)
	projectDir := filepath.Join(root, "demo")
	file := filepath.Join(projectDir, projectFileName)
	empty := t.TempDir()
	withTemplate := t.TempDir()
	writeProject(t, withTemplate, "demo", `{"schema":1,"name":"Demo"}`)
	if err := os.WriteFile(filepath.Join(withTemplate, projectFileName), []byte(`{"schema":1,"name":"Template"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	const (
		missingWarning    = "-projects 指定的路徑不存在：要給專案根目錄（放各專案資料夾的上層目錄）"
		notDirWarning     = "-projects 指定的路徑不是目錄：要給專案根目錄（放各專案資料夾的上層目錄）"
		unreadableWarning = "-projects 指定的路徑無法讀取：要給專案根目錄（放各專案資料夾的上層目錄）"
		projectDirWarning = "-projects 指定的是單一專案的資料夾：要給它的上層目錄（專案根目錄）"
	)
	cases := []struct {
		name  string
		value string
		want  string
	}{
		{"not given", "", ""},
		{"blank", "  ", ""},
		{"project root", root, ""},
		{"empty directory", empty, ""},
		{"root with a template project.json", withTemplate, ""},
		{"missing", filepath.Join(root, "missing"), missingWarning},
		{"file", file, notDirWarning},
		{"project folder", projectDir, projectDirWarning},
	}
	if runtime.GOOS != "windows" {
		cases = append(cases, struct {
			name  string
			value string
			want  string
		}{"path below a file", filepath.Join(file, "sub"), unreadableWarning})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			projects, _ := loadProjects(strings.TrimSpace(tc.value))
			if got := projectsFlagWarning(tc.value, len(projects)); got != tc.want {
				t.Errorf("projectsFlagWarning(%q, %d) = %q, want %q", tc.value, len(projects), got, tc.want)
			}
		})
	}

	for value, want := range map[string]string{
		filepath.Join(root, "missing"): missingWarning,
		file:                           notDirWarning,
	} {
		if got := projectsFlagWarning(value, 1); got != want {
			t.Errorf("projectsFlagWarning(%q, 1) = %q, want %q regardless of loaded projects", value, got, want)
		}
	}
}
