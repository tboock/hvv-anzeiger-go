package web

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/go-cmp/cmp"
)

// goldenFiles are the expectations of the scenario tests: one file per
// scenario, and below pages/ the pages these files refer to.
type goldenFiles struct {
	dir string
	// update writes the files instead of comparing with them.
	update bool
	// used holds the files, relative to dir, that a scenario referred to.
	used map[string]bool
}

func newGoldenFiles(dir string, update bool) *goldenFiles {
	return &goldenFiles{dir: dir, update: update, used: make(map[string]bool)}
}

// compare returns how text and the pages it refers to differ from the file
// name and the page files that one refers to, or "" if they do not. While
// updating it writes the files and returns "".
func (g *goldenFiles) compare(name, text string, pages map[string]string) (diff string, err error) {
	g.used[name] = true
	if g.update {
		for page, content := range pages {
			g.used[filepath.Join("pages", page)] = true
			if err := g.write(filepath.Join("pages", page), content); err != nil {
				return "", err
			}
		}
		return "", g.write(name, text)
	}

	data, err := os.ReadFile(filepath.Join(g.dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return "", errors.New("there are none yet; run the test with -update and review what it writes")
	}
	if err != nil {
		return "", err
	}
	want, err := withPages(string(data), func(page string) (string, error) {
		g.used[filepath.Join("pages", page)] = true
		content, err := os.ReadFile(filepath.Join(g.dir, "pages", page))
		return string(content), err
	})
	if err != nil {
		return "", err
	}
	got, err := withPages(text, func(page string) (string, error) {
		content, ok := pages[page]
		if !ok {
			return "", fmt.Errorf("the scenario refers to the page %s without showing it", page)
		}
		return content, nil
	})
	if err != nil {
		return "", err
	}
	return cmp.Diff(want, got), nil
}

// withPages returns the lines of text, each reference to a page file
// followed by the lines of that file.
func withPages(text string, read func(page string) (string, error)) ([]string, error) {
	var lines []string
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, "\n")
		lines = append(lines, line)
		page, found := strings.CutPrefix(line, pageReference)
		if !found {
			continue
		}
		content, err := read(page)
		if err != nil {
			return nil, err
		}
		for line := range strings.Lines(content) {
			lines = append(lines, "  | "+strings.TrimRight(line, "\n"))
		}
	}
	return lines, nil
}

func (g *goldenFiles) write(name, content string) error {
	path := filepath.Join(g.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

// leftover returns the files below dir that no scenario referred to, in
// order. It is meaningful only after every scenario was compared.
func (g *goldenFiles) leftover() ([]string, error) {
	var names []string
	err := filepath.WalkDir(g.dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name, err := filepath.Rel(g.dir, path)
		if err != nil {
			return err
		}
		if !g.used[name] {
			names = append(names, name)
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	slices.Sort(names)
	return names, err
}

// remove deletes files below dir.
func (g *goldenFiles) remove(names []string) error {
	for _, name := range names {
		if err := os.Remove(filepath.Join(g.dir, name)); err != nil {
			return err
		}
	}
	return nil
}
