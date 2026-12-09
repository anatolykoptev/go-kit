// Package agentfiles loads an agent's Markdown workspace from an [fs.FS].
//
// AGENTS.md is the entry file. Start sections with exact column-zero headings
// "## Always loaded", "## Skills", and optionally "## Memory". Sections contain
// blank lines and column-zero -, *, or + bullets followed by whitespace and a
// path. Skill paths may be followed by " — " and selection guidance. Memory paths
// require a character cap in parentheses. A column-zero # heading, one of the
// exact breaks "---", "***", or "___", or EOF ends a section. Any other line in a
// section is an error. Delete a declaration line to disable it. A comment opener
// ("<!--") or a fenced code block (``` or ~~~) anywhere in AGENTS.md causes Load to fail. Paths must be unique under
// Unicode case folding, including AGENTS.md.
//
//	# Assistant
//
//	## Always loaded
//	- SOUL.md
//
//	## Skills
//	- skills/review.md — when reviewing a change
//
//	## Memory
//	- memory/MEMORY.md (2200)
//
// All of AGENTS.md becomes the first prompt section. Sections use the header
// "## <relative path>" followed by a blank line and the original file bytes.
// Two newlines separate sections. Memory caps are positive counts of Unicode code points,
// including whitespace and line endings. Byte caps count raw file bytes,
// including the entry file and all skills, regardless of which skills are
// selected. Generated headers and separators are outside the caps.
//
// Both filesystems must implement [fs.ReadLinkFS] so the loader can reject
// symlinks in declared paths. CLAUDE.md may be an alias symlink for other tools.
// Use [os.DirFS] for a trusted disk workspace or [os.Root.FS] for confinement
// when the directory can change concurrently.
//
// For example, load static files from a workspace and memory from a runtime
// directory with the same relative memory paths:
//
//	set, err := agentfiles.Load(os.DirFS("workspace"), agentfiles.Options{
//		MaxFileBytes:  64 << 10,
//		MaxTotalBytes: 256 << 10,
//	})
//	if err != nil {
//		return err
//	}
//	system := set.System("review")
//	memory, err := set.Memory(os.DirFS("runtime"))
package agentfiles
