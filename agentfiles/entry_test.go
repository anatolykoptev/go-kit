package agentfiles

import (
	"io/fs"
	"slices"
	"strings"
	"testing"
)

func FuzzParseEntry(f *testing.F) {
	f.Add("## Always loaded\n- SOUL.md\n## Skills\n- skills/check.md — when reviewing\n## Memory\n- memory/USER.md (30)\n")
	f.Add("## Always loaded\n- ../SOUL.md\n## Skills\n")
	f.Add("```md\n## Skills\n```\n")
	f.Add("## Always loaded\r\n\r\n## Skills\r\n")

	f.Fuzz(func(t *testing.T, body string) {
		decl, err := parseEntry(body)
		if err != nil {
			return
		}
		seen := []string{entryFile}
		checkPath := func(name string) {
			t.Helper()
			duplicate := slices.ContainsFunc(seen, func(other string) bool { return strings.EqualFold(other, name) })
			if duplicate || !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:") || strings.EqualFold(name, "CLAUDE.md") {
				t.Fatalf("parser accepted a duplicate or invalid path %q", name)
			}
			seen = append(seen, name)
		}
		for _, name := range decl.always {
			checkPath(name)
		}
		for _, skill := range decl.skills {
			checkPath(skill.Path)
			if skill.Name == "" || strings.Contains(skill.Name, "/") || skill.Path != "skills/"+skill.Name+".md" {
				t.Fatalf("parser accepted an invalid skill: %#v", skill)
			}
		}
		for _, entry := range decl.memory {
			checkPath(entry.path)
			if entry.maxChars <= 0 {
				t.Fatalf("parser accepted an invalid memory cap: %#v", entry)
			}
		}
	})
}
