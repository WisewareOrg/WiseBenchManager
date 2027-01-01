package records

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"path"
)

// maxUnpacked bounds the memory one archive may take.
const maxUnpacked = 256 << 20

// Files is what a run kept of a build, by path.
type Files map[string]string

// ReadArchive reads the gzipped tar a pipeline keeps of a build.
func ReadArchive(packed []byte) (Files, error) {
	unzipped, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, fmt.Errorf("the kept files are not a gzipped tar: %w", err)
	}
	files, archive := Files{}, tar.NewReader(io.LimitReader(unzipped, maxUnpacked))
	for {
		h, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return nil, fmt.Errorf("the kept files cannot be read: %w", err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		text, err := io.ReadAll(archive)
		if err != nil {
			return nil, fmt.Errorf("the kept files cannot be read: %w", err)
		}
		files[path.Clean(h.Name)] = string(text)
	}
}
