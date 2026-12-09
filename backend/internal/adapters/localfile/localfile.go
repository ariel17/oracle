// Package localfile implements ports.SpecSource for specs on the local disk
// (FR-01). Markdown is read as-is; PDF is not supported yet (#13).
package localfile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/ariel17/oracle/backend/internal/domain"
	"github.com/ariel17/oracle/backend/internal/ports"
)

// MaxSize bounds the files Oracle opens. A 30-page spec is well under 1 MiB.
const MaxSize = 8 << 20

// ErrUnsupportedFormat is returned for files Oracle can't read yet.
var ErrUnsupportedFormat = errors.New("unsupported file format")

var markdownExt = map[string]bool{".md": true, ".markdown": true, ".mdx": true}

// Source reads specs from the local filesystem.
type Source struct{}

var _ ports.SpecSource = Source{}

// Fetch implements ports.SpecSource. ref.Source must be domain.SourceFile and
// ref.Path an absolute path.
func (Source) Fetch(ctx context.Context, ref ports.SpecRef) (ports.Spec, error) {
	if err := ctx.Err(); err != nil {
		return ports.Spec{}, fmt.Errorf("local file: %w", err)
	}
	if ref.Source != domain.SourceFile {
		return ports.Spec{}, fmt.Errorf("local file: source %q is not a file", ref.Source)
	}
	if !filepath.IsAbs(ref.Path) {
		return ports.Spec{}, fmt.Errorf("local file: path must be absolute")
	}
	ext := strings.ToLower(filepath.Ext(ref.Path))
	switch {
	case markdownExt[ext]:
	case ext == ".pdf":
		return ports.Spec{}, fmt.Errorf("local file: PDF: %w (Markdown only for now)", ErrUnsupportedFormat)
	default:
		return ports.Spec{}, fmt.Errorf("local file: %q: %w", ext, ErrUnsupportedFormat)
	}

	f, err := os.Open(ref.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return ports.Spec{}, fmt.Errorf("local file %s: %w", filepath.Base(ref.Path), ports.ErrNotFound)
	}
	if err != nil {
		return ports.Spec{}, fmt.Errorf("local file: open: %w", err)
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil {
		return ports.Spec{}, fmt.Errorf("local file: stat: %w", err)
	} else if st.IsDir() {
		return ports.Spec{}, fmt.Errorf("local file: %s is a directory", filepath.Base(ref.Path))
	}

	content, err := io.ReadAll(io.LimitReader(f, MaxSize+1))
	if err != nil {
		return ports.Spec{}, fmt.Errorf("local file: read: %w", err)
	}
	if len(content) > MaxSize {
		return ports.Spec{}, fmt.Errorf("local file: %s is larger than %d MiB", filepath.Base(ref.Path), MaxSize>>20)
	}
	sum := sha256.Sum256(content)
	return ports.Spec{
		Ref:         ref,
		Title:       title(content, ref.Path),
		Content:     content,
		ContentHash: hex.EncodeToString(sum[:]),
	}, nil
}

// title is the first level-1 heading, or the file name without extension.
func title(content []byte, path string) string {
	for _, line := range strings.Split(string(content), "\n") {
		if t, ok := strings.CutPrefix(strings.TrimSpace(line), "# "); ok && strings.TrimSpace(t) != "" {
			return strings.TrimSpace(t)
		}
	}
	return strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
}
