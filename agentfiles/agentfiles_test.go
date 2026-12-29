package agentfiles_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/anatolykoptev/go-kit/agentfiles"
)

const emptyEntry = "## Always loaded\n\n## Skills\n"

func TestLoadDeclarations(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, entry, wantErr string
	}{
		{name: "empty sections", entry: emptyEntry},
		{name: "missing entry", wantErr: "AGENTS.md"},
		{name: "missing always loaded", entry: "## Skills\n", wantErr: "## Always loaded"},
		{name: "missing skills", entry: "## Always loaded\n", wantErr: "## Skills"},
		{name: "indented heading", entry: " ## Always loaded\n## Skills\n", wantErr: "missing heading ## Always loaded"},
		{name: "heading with trailing space", entry: "## Skills \n## Always loaded\n", wantErr: "missing heading ## Skills"},
		{name: "wrong heading level", entry: "### Skills\n## Always loaded\n", wantErr: "missing heading ## Skills"},
		{name: "duplicate heading", entry: emptyEntry + "## Skills\n", wantErr: "duplicate heading"},
		{name: "empty list item", entry: emptyEntry + "- \n", wantErr: "empty file declaration"},
		{name: "empty asterisk item", entry: emptyEntry + "*\t\n", wantErr: "line 4: empty file declaration"},
		{name: "missing bullet separator", entry: emptyEntry + "+skills/a.md\n- skills/a.md\n", wantErr: "line 4:"},
		{name: "ordered item", entry: emptyEntry + "1. skills/a.md\n", wantErr: "line 4:"},
		{name: "duplicate file", entry: "## Always loaded\n- SOUL.md\n- SOUL.md\n## Skills\n", wantErr: "SOUL.md"},
		{name: "duplicate across sections", entry: "## Always loaded\n- skills/a.md\n## Skills\n- skills/a.md\n", wantErr: "skills/a.md"},
		{name: "duplicate entry", entry: "## Always loaded\n- AGENTS.md\n## Skills\n", wantErr: "AGENTS.md"},
		{name: "case-insensitive entry", entry: emptyEntry + "## Memory\n- agents.MD (50)\n", wantErr: `duplicate file "agents.MD"`},
		{name: "case-insensitive paths", entry: emptyEntry + "## Memory\n- memory/A.md (10)\n- MEMORY/a.MD (20)\n", wantErr: `duplicate file "MEMORY/a.MD"`},
		{name: "Unicode case-insensitive paths", entry: emptyEntry + "## Memory\n- memory/Σ.md (10)\n- memory/ς.md (20)\n", wantErr: `duplicate file "memory/ς.md"`},
		{name: "alias", entry: "## Always loaded\n- CLAUDE.md\n## Skills\n", wantErr: "CLAUDE.md"},
		{name: "traversal", entry: "## Always loaded\n- notes/../SOUL.md\n## Skills\n", wantErr: "notes/../SOUL.md"},
		{name: "absolute", entry: "## Always loaded\n- /SOUL.md\n## Skills\n", wantErr: "/SOUL.md"},
		{name: "Windows path", entry: "## Always loaded\n- C:\\SOUL.md\n## Skills\n", wantErr: "C:"},
		{name: "missing always file", entry: "## Always loaded\n- MISSING.md\n## Skills\n", wantErr: "MISSING.md"},
		{name: "missing skill file", entry: emptyEntry + "- skills/missing.md\n", wantErr: "skills/missing.md"},
		{name: "nested skill", entry: emptyEntry + "- skills/topic/a.md\n", wantErr: "skills/topic/a.md"},
		{name: "memory cap missing", entry: emptyEntry + "## Memory\n- memory/A.md\n", wantErr: "memory/A.md"},
		{name: "memory cap invalid", entry: emptyEntry + "## Memory\n- memory/A.md (0)\n", wantErr: "memory/A.md"},
		{name: "memory cap overflow", entry: emptyEntry + "## Memory\n- memory/A.md (999999999999999999999)\n", wantErr: "memory/A.md"},
		{name: "memory traversal", entry: emptyEntry + "## Memory\n- ../A.md (10)\n", wantErr: "../A.md"},
		{name: "memory duplicate", entry: emptyEntry + "## Memory\n- memory/A.md (10)\n- memory/A.md (20)\n", wantErr: "memory/A.md"},
		{name: "prose in section", entry: emptyEntry + "\nProse\n- skills/a.md\n", wantErr: "line 5:"},
		{name: "fence in section", entry: emptyEntry + "```md\n- skills/a.md\n```\n", wantErr: "fenced code blocks are not supported in AGENTS.md"},
		{name: "nested bullet", entry: emptyEntry + "- skills/a.md\n  - skills/nested.md\n", wantErr: "line 5:"},
		{name: "deep indentation", entry: emptyEntry + "    - skills/a.md\n", wantErr: "line 4:"},
		{name: "tab-indented bullet", entry: emptyEntry + "\t+ skills/a.md\n", wantErr: "line 4:"},
		{name: "indented heading in section", entry: emptyEntry + "  ## Notes\n", wantErr: "line 4:"},
		{name: "indented break in section", entry: emptyEntry + "  ---\n", wantErr: "line 4:"},
		{name: "hash without heading separator", entry: emptyEntry + "#tag\n", wantErr: "line 4:"},
		{name: "commented heading", entry: "<!--\n## Skills\n-->\n## Always loaded\n", wantErr: "comments are not supported in AGENTS.md"},
		{name: "list item opens comment", entry: emptyEntry + "- skills/a.md — example <!--\n## Memory\n- memory/hidden.md (40)\n-->\n", wantErr: "comments are not supported in AGENTS.md"},
		{name: "comment marker in fenced code", entry: "```md\n<!--\n```\n" + emptyEntry, wantErr: "comments are not supported in AGENTS.md"},
		// Mutant: drop the fence refusal in parseEntry; the example section below is then read as live declarations.
		{name: "fenced example section", entry: emptyEntry + "# Examples\n```md\n## Memory\n- memory/example.md (40)\n---\n```\n", wantErr: "fenced code blocks are not supported in AGENTS.md"},
		{name: "tilde fence", entry: emptyEntry + "~~~\nx\n~~~\n", wantErr: "fenced code blocks are not supported in AGENTS.md"},
		{name: "blockquoted fence", entry: emptyEntry + "# Examples\n> ```\n> - x.md\n> ```\n", wantErr: "fenced code blocks are not supported in AGENTS.md"},
		{name: "comment marker in trailing inline code", entry: emptyEntry + "# Notes\nExample: `<!--`", wantErr: "comments are not supported in AGENTS.md"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := fstest.MapFS{
				"SOUL.md":     {Data: []byte("soul")},
				"skills/a.md": {Data: []byte("skill")},
				"CLAUDE.md":   {Data: []byte(emptyEntry)},
			}
			if tc.entry != "" {
				root["AGENTS.md"] = &fstest.MapFile{Data: []byte(tc.entry)}
			}
			_, err := agentfiles.Load(root, agentfiles.Options{})
			if tc.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Load error = %v, want error containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestLoadDeclarationBoundaries(t *testing.T) {
	t.Parallel()

	for _, terminator := range []string{"# Notes", "### Notes", "---", "***", "___"} {
		t.Run(terminator, func(t *testing.T) {
			t.Parallel()
			entry := "Intro\r\n  * not-declared.md\r\n## Always loaded\r\n \t\r\n- SOUL.md\r\n" +
				terminator + "\r\nProse\r\n- not-declared.md\r\n  ## Memory\r\n- memory/ignored.md (40)\r\n" +
				"## Skills\r\n+ skills/a.md"
			root := fstest.MapFS{
				"AGENTS.md":         {Data: []byte(entry)},
				"SOUL.md":           {Data: []byte("soul")},
				"skills/a.md":       {Data: []byte("skill")},
				"memory/ignored.md": {Data: []byte("ignored")},
			}
			set, err := agentfiles.Load(root, agentfiles.Options{})
			if err != nil {
				t.Fatal(err)
			}
			want := "## AGENTS.md\n\n" + entry + "\n\n## SOUL.md\n\nsoul\n\n## skills/a.md\n\nskill"
			if got := set.System("a"); got != want {
				t.Fatalf("System = %q, want %q", got, want)
			}
			if got, err := set.Memory(nil); got != "" || err != nil {
				t.Fatalf("Memory = %q, %v, want empty memory", got, err)
			}
		})
	}
}

func TestLoadBulletMarkers(t *testing.T) {
	t.Parallel()

	entry := "## Always loaded\n-\tA.md\n*   B.md\n+\t C.md\n- D.md\n## Skills\n"
	root := fstest.MapFS{
		"AGENTS.md": {Data: []byte(entry)},
		"A.md":      {Data: []byte("a")},
		"B.md":      {Data: []byte("b")},
		"C.md":      {Data: []byte("c")},
		"D.md":      {Data: []byte("d")},
	}
	set, err := agentfiles.Load(root, agentfiles.Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := "## AGENTS.md\n\n" + entry + "\n\n## A.md\n\na\n\n## B.md\n\nb\n\n## C.md\n\nc\n\n## D.md\n\nd"
	if got := set.System(); got != want {
		t.Fatalf("System = %q, want %q", got, want)
	}
}

func TestLoadDirFS(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	entry := "## Always loaded\n- SOUL.md\n## Skills\n"
	writeFile(t, dir, "AGENTS.md", entry)
	writeFile(t, dir, "SOUL.md", "Identity")
	if err := os.Symlink("AGENTS.md", filepath.Join(dir, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	root := os.DirFS(dir)
	if _, err := agentfiles.Load(root, agentfiles.Options{}); err != nil {
		t.Fatal(err)
	}
	confined, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer confined.Close()
	if _, err := agentfiles.Load(confined.FS(), agentfiles.Options{}); err != nil {
		t.Fatal(err)
	}

	outside := t.TempDir()
	writeFile(t, outside, "OUTSIDE.md", "outside text")
	if err := os.Symlink(filepath.Join(outside, "OUTSIDE.md"), filepath.Join(dir, "leaf.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "nested")); err != nil {
		t.Fatal(err)
	}
	wrapped := struct{ fs.FS }{root}
	for _, name := range []string{"leaf.md", "nested/OUTSIDE.md"} {
		writeFile(t, dir, "AGENTS.md", "## Always loaded\n- "+name+"\n## Skills\n")
		for _, fsys := range []fs.FS{root, confined.FS()} {
			if _, err := agentfiles.Load(fsys, agentfiles.Options{}); err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("Load error = %v, want error for %s", err, name)
			}
		}
		if _, err := agentfiles.Load(wrapped, agentfiles.Options{}); err == nil || !strings.Contains(err.Error(), "fs.ReadLinkFS") {
			t.Errorf("Load %s through wrapped os.DirFS: error = %v, want fs.ReadLinkFS error", name, err)
		}

		writeFile(t, dir, "AGENTS.md", emptyEntry+"## Memory\n- "+name+" (40)\n")
		set, err := agentfiles.Load(root, agentfiles.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := set.Memory(wrapped); got != "" || err == nil || !strings.Contains(err.Error(), "fs.ReadLinkFS") {
			t.Errorf("Memory %s through wrapped os.DirFS = %q, %v, want fs.ReadLinkFS error", name, got, err)
		}
	}
}

func TestByteCaps(t *testing.T) {
	t.Parallel()

	entry := emptyEntry + "- skills/a.md\n"
	root := fstest.MapFS{
		"AGENTS.md":   {Data: []byte(entry)},
		"skills/a.md": {Data: []byte("a")},
	}
	cases := []struct {
		name    string
		opts    agentfiles.Options
		wantErr string
	}{
		{name: "exact limits", opts: agentfiles.Options{MaxFileBytes: len(entry), MaxTotalBytes: len(entry) + 1}},
		{name: "entry per-file cap", opts: agentfiles.Options{MaxFileBytes: len(entry) - 1}, wantErr: "AGENTS.md"},
		{name: "skill total cap", opts: agentfiles.Options{MaxTotalBytes: len(entry)}, wantErr: "skills/a.md"},
		{name: "negative cap", opts: agentfiles.Options{MaxTotalBytes: -1}, wantErr: "MaxTotalBytes"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := agentfiles.Load(root, tc.opts)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Load error = %v, want error containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestMemory(t *testing.T) {
	t.Parallel()

	entry := emptyEntry + "## Memory\n- memory/A.md (2)\n- memory/B.md (1)\n"
	static := fstest.MapFS{
		"AGENTS.md":   {Data: []byte(entry)},
		"memory/A.md": {Data: []byte("ab")},
	}
	set, err := agentfiles.Load(static, agentfiles.Options{MaxTotalBytes: len(entry) + len("é😺")})
	if err != nil {
		t.Fatal(err)
	}
	checkMemory := func(mem fs.FS, want string) {
		t.Helper()
		got, err := set.Memory(mem)
		if err != nil || got != want {
			t.Fatalf("Memory = %q, %v, want %q", got, err, want)
		}
	}
	checkMemory(nil, "## memory/A.md\n\nab")
	checkMemory(fstest.MapFS{}, "")

	runtime := fstest.MapFS{"memory/A.md": {Data: []byte("é😺")}}
	checkMemory(runtime, "## memory/A.md\n\né😺")
	runtime["memory/A.md"].Data = []byte("ok")
	checkMemory(runtime, "## memory/A.md\n\nok")
	runtime["memory/B.md"] = &fstest.MapFile{Data: []byte("b")}
	checkMemory(runtime, "## memory/A.md\n\nok\n\n## memory/B.md\n\nb")

	runtime["memory/A.md"].Data = []byte("abc")
	if got, err := set.Memory(runtime); got != "" || err == nil || !strings.Contains(err.Error(), `"memory/A.md" exceeds character cap`) {
		t.Fatalf("Memory = %q, %v, want character cap error naming memory/A.md", got, err)
	}
	runtime["memory/A.md"].Data = []byte("é😺")
	if got, err := set.Memory(runtime); got != "" || err == nil || !strings.Contains(err.Error(), `"memory/B.md" exceeds total byte cap`) {
		t.Fatalf("Memory = %q, %v, want total byte cap error naming memory/B.md", got, err)
	}
}

func TestMissingStaticFileWrapsError(t *testing.T) {
	t.Parallel()
	_, err := agentfiles.Load(fstest.MapFS{}, agentfiles.Options{})
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Load error = %v, want fs.ErrNotExist", err)
	}
}

func TestSystemGolden(t *testing.T) {
	t.Parallel()

	root := fstest.MapFS{
		"AGENTS.md": {Data: []byte(`# Workspace

Talk to the owner.

## Always loaded
- TOOLS.md
- SOUL.md

## Skills
- skills/review.md — when reviewing
- skills/search.md

## Memory
- memory/USER.md (50)`)},
		"SOUL.md":          {Data: []byte("Keep it short.")},
		"TOOLS.md":         {Data: []byte("Look up facts.")},
		"skills/review.md": {Data: []byte("Check the diff.\n")},
		"skills/search.md": {Data: []byte("Find the source.")},
	}
	set, err := agentfiles.Load(root, agentfiles.Options{})
	if err != nil {
		t.Fatal(err)
	}
	wantSkills := []agentfiles.Skill{
		{Name: "review", Path: "skills/review.md", When: "when reviewing"},
		{Name: "search", Path: "skills/search.md"},
	}
	skills := set.Skills()
	if !slices.Equal(skills, wantSkills) {
		t.Fatalf("Skills = %#v, want %#v", skills, wantSkills)
	}
	skills[0] = agentfiles.Skill{}
	if !slices.Equal(set.Skills(), wantSkills) {
		t.Fatal("caller changed the skill catalog")
	}

	golden, err := os.ReadFile("testdata/system.golden")
	if err != nil {
		t.Fatal(err)
	}
	stable := set.System()
	if !strings.HasPrefix(string(golden), stable+"\n\n## skills/search.md\n") {
		t.Fatalf("unexpected stable prefix:\n%s", stable)
	}
	root["SOUL.md"].Data = []byte("edit after load")
	got := set.System("search", "unknown", "review", "search")
	if got != string(golden) {
		t.Fatalf("System = %q\nwant      %q", got, golden)
	}
	if got != set.System("search", "review") {
		t.Fatal("prompt changed with identical selected skills")
	}
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
