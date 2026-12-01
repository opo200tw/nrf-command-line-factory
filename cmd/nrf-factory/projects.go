package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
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
	projectNameMaxRunes = 40
)

// projectIDPattern is what a project folder name (the project id) must match.
var projectIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// project is one firmware project loaded from its project profile. The zero
// value is the implicit default project used when no profile is loaded.
type project struct {
	id   string
	name string
}

// projectFile is the on-disk project profile. Unknown fields are ignored so
// later schema additions do not break older builds.
type projectFile struct {
	Schema int    `json:"schema"`
	Name   string `json:"name"`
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
			warnings = append(warnings, projectWarning(displayProjectID(id), "資料夾是符號連結，已略過"))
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

	var profile projectFile
	if err := json.Unmarshal(data, &profile); err != nil {
		return project{}, projectWarning(id, projectFileName+" 不是有效的 JSON"), false
	}
	if profile.Schema != projectSchema {
		return project{}, projectWarning(id, "不支援的 schema（必須為 1）"), false
	}
	name := strings.TrimSpace(profile.Name)
	if n := utf8.RuneCountInString(name); n < 1 || n > projectNameMaxRunes {
		return project{}, projectWarning(id, "name 必須是 1 到 40 個字元"), false
	}
	if strings.IndexFunc(name, isHiddenNameRune) >= 0 {
		return project{}, projectWarning(id, "name 不可包含控制字元或不可見的格式字元"), false
	}
	return project{id: id, name: name}, "", true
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
