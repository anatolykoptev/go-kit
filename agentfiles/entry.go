package agentfiles

import (
	"errors"
	"fmt"
	"io/fs"
	"iter"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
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
	var decl declarations
	seen := map[string]bool{foldPath(entryFile): true}
	headings := make(map[string]bool)
	var heading string
	for lineNumber, line := range declarationLines(body) {
		switch line {
		case alwaysHeading, skillsHeading, memoryHeading:
			if headings[line] {
				return declarations{}, fmt.Errorf("line %d: duplicate heading %s", lineNumber, line)
			}
			headings[line] = true
			heading = line
		case "":
		default:
			if heading == "" {
				continue
			}
			item, err := declarationItem(line)
			if err != nil {
				return declarations{}, fmt.Errorf("line %d: %w", lineNumber, err)
			}
			if item == "" {
				heading = ""
				continue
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

// An empty item with no error is prose and ends the declaration section.
func declarationItem(line string) (string, error) {
	if strings.ContainsRune("-*+", rune(line[0])) {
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
	marker := strings.TrimLeft(line, "0123456789")
	if len(marker) < len(line) && (strings.HasPrefix(marker, ".") || strings.HasPrefix(marker, ")")) {
		next, _ := utf8.DecodeRuneInString(marker[1:])
		if len(marker) == 1 || unicode.IsSpace(next) {
			return "", errors.New("file declaration needs an unordered list bullet (-, *, or +)")
		}
	}
	return "", nil
}

// Skip code and HTML comments and retain the original line numbers for errors.
func declarationLines(body string) iter.Seq2[int, string] {
	return func(yield func(int, string) bool) {
		var fence string
		var inComment bool
		lineNumber := 0
		for raw := range strings.SplitSeq(strings.TrimPrefix(body, "\uFEFF"), "\n") {
			lineNumber++
			if inComment {
				inComment = !strings.Contains(raw, "-->")
				continue
			}
			line := strings.TrimLeft(raw, " ")
			const maxIndent = 3
			if len(raw)-len(line) > maxIndent || strings.HasPrefix(line, "\t") {
				continue
			}
			marker, rest := fenceMarker(line)
			if fence != "" {
				if strings.HasPrefix(marker, fence) && rest == "" {
					fence = ""
				}
				continue
			}
			if comment, opened := strings.CutPrefix(line, "<!--"); opened {
				inComment = !strings.Contains(comment, "-->")
				continue
			}
			fence = marker
			if !yield(lineNumber, strings.TrimRight(line, " \t\r")) {
				return
			}
		}
	}
}

func fenceMarker(line string) (marker, rest string) {
	if line == "" || (line[0] != '`' && line[0] != '~') {
		return "", ""
	}
	i := 1
	for i < len(line) && line[i] == line[0] {
		i++
	}
	const minFence = 3
	if i < minFence {
		return "", ""
	}
	return line[:i], strings.TrimSpace(line[i:])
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
