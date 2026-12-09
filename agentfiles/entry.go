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

// refuseHiddenBlocks rejects the Markdown constructs that could hide a declaration from a reader or show one to the
// parser that a reader takes for an example: HTML comments and fenced code blocks.
func refuseHiddenBlocks(body string) error {
	if strings.Contains(body, "<!--") {
		return errors.New("comments are not supported in AGENTS.md (delete a line to disable it)")
	}
	// Any fence marker counts, wherever it sits: a fence inside a blockquote or list item is still a fence.
	if strings.Contains(body, "```") || strings.Contains(body, "~~~") {
		return errors.New("fenced code blocks are not supported in AGENTS.md (keep examples out of the entry file)")
	}
	return nil
}

func parseEntry(body string) (declarations, error) {
	if err := refuseHiddenBlocks(body); err != nil {
		return declarations{}, err
	}
	p := entryParser{seen: map[string]bool{foldPath(entryFile): true}, headings: map[string]bool{}}
	lineNumber := 0
	for raw := range strings.SplitSeq(body, "\n") {
		lineNumber++
		if err := p.line(strings.TrimSuffix(raw, "\r")); err != nil {
			return declarations{}, fmt.Errorf("line %d: %w", lineNumber, err)
		}
	}
	for _, required := range []string{alwaysHeading, skillsHeading} {
		if !p.headings[required] {
			return declarations{}, fmt.Errorf("missing heading %s", required)
		}
	}
	return p.decl, nil
}

// entryParser is parseEntry's state: the declarations so far, the paths seen (case-folded), the declaration
// headings met and the section the current line belongs to ("" outside one).
type entryParser struct {
	decl     declarations
	seen     map[string]bool
	headings map[string]bool
	heading  string
}

func (p *entryParser) line(line string) error {
	switch line {
	case alwaysHeading, skillsHeading, memoryHeading:
		if p.headings[line] {
			return fmt.Errorf("duplicate heading %s", line)
		}
		p.headings[line] = true
		p.heading = line
		return nil
	case "---", "***", "___":
		p.heading = ""
		return nil
	}
	if isHeading(line) {
		p.heading = ""
		return nil
	}
	if p.heading == "" || strings.TrimSpace(line) == "" {
		return nil
	}
	item, err := declarationItem(line)
	if err != nil {
		return err
	}
	return p.decl.add(p.seen, p.heading, item)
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
