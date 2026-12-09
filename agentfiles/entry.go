package agentfiles

import (
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"
	"unicode"
)

const (
	alwaysHeading = "## Always loaded"
	skillsHeading = "## Skills"
	memoryHeading = "## Memory"
)

type memoryFile struct {
	path     string
	maxChars int
}

type declarations struct {
	always []string
	skills []Skill
	memory []memoryFile
}

func parseEntry(body string) (declarations, error) {
	if strings.Contains(body, "<!--") {
		return declarations{}, errors.New("comments are not supported in AGENTS.md (delete a line to disable it)")
	}

	var decl declarations
	seen := map[string]bool{foldPath(entryFile): true}
	headings := make(map[string]bool)
	var heading string
	lineNumber := 0
	for raw := range strings.SplitSeq(body, "\n") {
		lineNumber++
		line := strings.TrimSuffix(raw, "\r")
		switch line {
		case alwaysHeading, skillsHeading, memoryHeading:
			if headings[line] {
				return declarations{}, fmt.Errorf("line %d: duplicate heading %s", lineNumber, line)
			}
			headings[line] = true
			heading = line
		case "---", "***", "___":
			heading = ""
		default:
			if isHeading(line) {
				heading = ""
				continue
			}
			if heading == "" || strings.TrimSpace(line) == "" {
				continue
			}
			item, err := declarationItem(line)
			if err != nil {
				return declarations{}, fmt.Errorf("line %d: %w", lineNumber, err)
			}
			if err := decl.add(seen, heading, item); err != nil {
				return declarations{}, fmt.Errorf("line %d: %w", lineNumber, err)
			}
		}
	}
	for _, required := range []string{alwaysHeading, skillsHeading} {
		if !headings[required] {
			return declarations{}, fmt.Errorf("missing heading %s", required)
		}
	}
	return decl, nil
}

func isHeading(line string) bool {
	rest := strings.TrimLeft(line, "#")
	level := len(line) - len(rest)
	return level >= 1 && level <= 6 && (rest == "" || rest[0] == ' ' || rest[0] == '\t')
}

func declarationItem(line string) (string, error) {
	if !strings.ContainsRune("-*+", rune(line[0])) {
		return "", errors.New("expected a column-0 file declaration (-, *, or +)")
	}
	rest := line[1:]
	item := strings.TrimLeftFunc(rest, unicode.IsSpace)
	if item == "" {
		return "", errors.New("empty file declaration")
	}
	if item == rest {
		return "", errors.New("file declaration bullet needs whitespace")
	}
	return strings.TrimRightFunc(item, unicode.IsSpace), nil
}

func (d *declarations) add(seen map[string]bool, heading, item string) error {
	name := item
	var when string
	var maxChars int
	switch heading {
	case skillsHeading:
		name, when, _ = strings.Cut(item, " — ")
	case memoryHeading:
		var capText string
		var found bool
		name, capText, found = strings.Cut(item, " (")
		digits, closed := strings.CutSuffix(capText, ")")
		n, err := strconv.Atoi(digits)
		if !found || !closed || err != nil || n <= 0 {
			return fmt.Errorf("%q needs a positive character cap in parentheses", name)
		}
		maxChars = n
	}
	if err := addPath(seen, name); err != nil {
		return err
	}

	switch heading {
	case alwaysHeading:
		d.always = append(d.always, name)
	case skillsHeading:
		base, inSkills := strings.CutPrefix(name, "skills/")
		skill, markdown := strings.CutSuffix(base, ".md")
		if !inSkills || !markdown || skill == "" || strings.Contains(base, "/") {
			return fmt.Errorf("skill %q must have path skills/<name>.md", name)
		}
		d.skills = append(d.skills, Skill{Name: skill, Path: name, When: when})
	case memoryHeading:
		d.memory = append(d.memory, memoryFile{path: name, maxChars: maxChars})
	}
	return nil
}

func addPath(seen map[string]bool, name string) error {
	if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:") ||
		strings.ContainsFunc(name, unicode.IsControl) || strings.EqualFold(name, "CLAUDE.md") {
		return fmt.Errorf("invalid workspace path %q", name)
	}
	key := foldPath(name)
	if seen[key] {
		return fmt.Errorf("duplicate file %q", name)
	}
	seen[key] = true
	return nil
}

func foldPath(name string) string {
	// Use the smallest rune in each Unicode simple-fold cycle as the map key.
	return strings.Map(func(r rune) rune {
		folded := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			folded = min(folded, next)
		}
		return folded
	}, name)
}
