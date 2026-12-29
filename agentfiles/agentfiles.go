package agentfiles

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
)

const entryFile = "AGENTS.md"

const symlinkMetadataRequired = "filesystem must implement fs.ReadLinkFS for symlink checks"

// Options limits the raw bytes read from a workspace. Zero disables a limit.
type Options struct {
	MaxFileBytes  int // Maximum bytes in any one file.
	MaxTotalBytes int // Maximum bytes across all static files and one memory snapshot.
}

// Skill is a skill declared in the entry file.
type Skill struct {
	Name string // Filename without the .md suffix.
	Path string // Slash-separated path relative to the static filesystem.
	When string // Optional guidance for selecting the skill.
}

// Set holds a snapshot of the static prompt and the declarations for runtime memory.
type Set struct {
	static    fs.ReadLinkFS
	system    string
	skills    []Skill
	skillText map[string]string
	memory    []memoryFile
	budget    byteBudget
}

// Load reads AGENTS.md and every declared always-loaded file and skill from static,
// which must implement [fs.ReadLinkFS].
func Load(static fs.FS, opts Options) (*Set, error) {
	if static == nil {
		return nil, errors.New("agentfiles: static filesystem is nil")
	}
	if opts.MaxFileBytes < 0 || opts.MaxTotalBytes < 0 {
		return nil, errors.New("agentfiles: MaxFileBytes and MaxTotalBytes must be nonnegative")
	}
	workspace, ok := static.(fs.ReadLinkFS)
	if !ok {
		return nil, errors.New("agentfiles: static " + symlinkMetadataRequired)
	}
	remaining := opts.MaxTotalBytes
	if remaining == 0 {
		remaining = -1
	}
	budget := byteBudget{maxFile: opts.MaxFileBytes, remaining: remaining}
	entry, err := budget.read(workspace, entryFile, 0)
	if err != nil {
		return nil, err
	}
	declared, err := parseEntry(entry)
	if err != nil {
		return nil, fmt.Errorf("agentfiles: %s: %w", entryFile, err)
	}

	var system strings.Builder
	appendFile(&system, entryFile, entry)
	for _, name := range declared.always {
		body, err := budget.read(workspace, name, 0)
		if err != nil {
			return nil, err
		}
		appendFile(&system, name, body)
	}
	skillText := make(map[string]string, len(declared.skills))
	for _, skill := range declared.skills {
		body, err := budget.read(workspace, skill.Path, 0)
		if err != nil {
			return nil, err
		}
		var section strings.Builder
		appendFile(&section, skill.Path, body)
		skillText[skill.Name] = section.String()
	}
	return &Set{
		static:    workspace,
		system:    system.String(),
		skills:    declared.skills,
		skillText: skillText,
		memory:    declared.memory,
		budget:    budget,
	}, nil
}

// System returns the static prompt followed by the named skills in argument order.
// Unknown names are ignored, and repeated names are included once.
func (s *Set) System(skills ...string) string {
	var prompt strings.Builder
	seen := make(map[string]bool)
	for _, name := range skills {
		if text, ok := s.skillText[name]; ok && !seen[name] {
			if prompt.Len() == 0 {
				prompt.WriteString(s.system)
			}
			prompt.WriteString(fileSeparator)
			prompt.WriteString(text)
			seen[name] = true
		}
	}
	if prompt.Len() == 0 {
		return s.system
	}
	return prompt.String()
}

// Skills returns a copy of the skill catalog in declaration order.
func (s *Set) Skills() []Skill {
	return slices.Clone(s.skills)
}

// Memory reads a fresh memory snapshot in declaration order. A nil mem uses the
// static filesystem. A non-nil mem must implement [fs.ReadLinkFS].
// Missing files are omitted. Any other read or cap error returns an empty
// block and an error naming the file.
func (s *Set) Memory(mem fs.FS) (string, error) {
	runtime := s.static
	if mem != nil {
		var ok bool
		runtime, ok = mem.(fs.ReadLinkFS)
		if !ok {
			return "", errors.New("agentfiles: memory " + symlinkMetadataRequired)
		}
	}
	budget := s.budget
	var block strings.Builder
	for _, entry := range s.memory {
		body, err := budget.read(runtime, entry.path, entry.maxChars)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		appendFile(&block, entry.path, body)
	}
	return block.String(), nil
}

const fileSeparator = "\n\n"

func appendFile(dst *strings.Builder, name, body string) {
	if dst.Len() > 0 {
		dst.WriteString(fileSeparator)
	}
	dst.WriteString("## ")
	dst.WriteString(name)
	dst.WriteString(fileSeparator)
	dst.WriteString(body)
}
