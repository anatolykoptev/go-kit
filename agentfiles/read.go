package agentfiles

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"unicode/utf8"
)

type byteBudget struct {
	maxFile   int
	remaining int // -1 means unlimited.
}

func (b *byteBudget) read(fsys fs.ReadLinkFS, name string, maxChars int) (string, error) {
	limit, capName := b.limit(maxChars)
	raw, err := readRegular(fsys, name, limit)
	if err != nil {
		return "", fmt.Errorf("agentfiles: %q: %w", name, err)
	}
	if int64(len(raw)) > limit {
		return "", fmt.Errorf("agentfiles: %q exceeds %s", name, capName)
	}
	if maxChars > 0 && utf8.RuneCount(raw) > maxChars {
		return "", fmt.Errorf("agentfiles: %q exceeds character cap (%d)", name, maxChars)
	}
	if b.remaining >= 0 {
		b.remaining -= len(raw)
	}
	return string(raw), nil
}

func (b byteBudget) limit(maxChars int) (int64, string) {
	size, capName := int64(math.MaxInt64), ""
	if b.maxFile > 0 {
		size, capName = int64(b.maxFile), "per-file byte cap"
	}
	if b.remaining >= 0 && int64(b.remaining) < size {
		size, capName = int64(b.remaining), "total byte cap"
	}
	if maxChars > 0 && int64(maxChars) <= math.MaxInt64/utf8.UTFMax {
		if charBytes := int64(maxChars) * utf8.UTFMax; charBytes < size {
			size, capName = charBytes, "character cap"
		}
	}
	return size, capName
}

func readRegular(fsys fs.ReadLinkFS, name string, limit int64) ([]byte, error) {
	if err := checkPath(fsys, name); err != nil {
		return nil, err
	}
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var r io.Reader = f
	if limit < math.MaxInt64 {
		r = io.LimitReader(f, limit+1)
	}
	return io.ReadAll(r)
}

// Check each component before opening the file, since Lstat follows symlinks
// in the parent path. For a concurrently writable directory, use os.Root.FS
// to keep the open confined even if a component changes after the check.
func checkPath(fsys fs.ReadLinkFS, name string) error {
	for i := 0; i < len(name); i++ {
		if name[i] != '/' {
			continue
		}
		prefix := name[:i]
		info, err := fsys.Lstat(prefix)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%q is not a directory", prefix)
		}
	}
	info, err := fsys.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		if info.Mode()&fs.ModeSymlink != 0 {
			return errors.New("symlinks are not allowed")
		}
		return fmt.Errorf("expected a regular file (mode %s)", info.Mode())
	}
	return nil
}
