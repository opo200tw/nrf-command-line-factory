package main

import (
	"os"
	"path/filepath"
	"reflect"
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
	writeProject(t, root, "alpha_1.0", `{"schema":1,"name":"Alpha","future":{"x":[1,2]}}`)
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
	want := projectWarning("linked-folder", "資料夾是符號連結，已略過")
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
