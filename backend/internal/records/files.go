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
	// The byte beyond the limit tells an archive that is cut from one that ends there.
	limited := &io.LimitedReader{R: unzipped, N: maxUnpacked + 1}
	files, err := unpacked(tar.NewReader(limited))
	if limited.N == 0 {
		err = fmt.Errorf("there is more than %d MB in them", maxUnpacked>>20)
	}
	if err != nil {
		return nil, fmt.Errorf("the kept files cannot be read: %w", err)
	}
	return files, nil
}

func unpacked(archive *tar.Reader) (Files, error) {
	files := Files{}
	for {
		h, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		text, err := io.ReadAll(archive)
		if err != nil {
			return nil, err
		}
		files[path.Clean(h.Name)] = string(text)
	}
}
