// Package agentfiles loads an agent's Markdown workspace from an [fs.FS].
//
// AGENTS.md is the entry file. Its level-two headings Always loaded and Skills
// are required, and Memory is optional. Headings inside code fences or HTML
// comments are ignored. Each declaration uses a -, *, or + bullet followed
// by whitespace. Paths must be unique under Unicode case folding, including
// AGENTS.md. A nonblank prose line or another heading ends the list. For example:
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
