package mock

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/klauspost/compress/zstd"
)

// Signature is what BitBake's signature file of a task holds.
type Signature struct {
	// Task is `do_<step>`.
	Task string
	// Hash is of all that the task is made from, and is left out when it is empty. Out is its unified one.
	Hash, Out string
	// Needs are the tasks it needs, each `<recipe>:do_<step>`.
	Needs []string
	// Variables have the value of each, and Files pairs of a name and a checksum, where a name can come more than once.
	Variables map[string]string
	Files     [][2]string
	// Taint is what makes the task run although nothing changed; empty for none.
	Taint string
}

// Stamp is the path of a signature file of a step of a recipe, up to the hash that ends it.
func Stamp(recipe, step string) string {
	return "tmp/stamps/cortex-poky-linux/" + recipe + "/1.0-r0.do_" + step + ".sigdata"
}

// Signed are the two files that a pipeline makes of BitBake's signature files, which are given by their paths without the
// hash at their end.
func Signed(files map[string]Signature) map[string]string {
	var paths, bodies strings.Builder
	for _, path := range slices.Sorted(maps.Keys(files)) {
		s := files[path]
		fmt.Fprintf(&paths, "%s.%x\n", path, sha256.Sum256([]byte(s.Hash)))
		hashes := map[string]string{}
		for _, need := range s.Needs {
			hashes[need] = "0"
		}
		body := object{
			"task": s.Task, "basehash": "0", "basehash_ignore_vars": object{"_set_object": []string{"BBPATH"}}, "taskhash_ignore_tasks": nil,
			"taskdeps": object{"_set_object": slices.Sorted(maps.Keys(s.Variables))}, "gendeps": object{}, "varvals": texts(s.Variables),
			"file_checksum_values": append([][2]string{}, s.Files...), "runtaskdeps": append([]string{}, s.Needs...),
			"runtaskhashes": hashes, "unihash": s.Out,
		}
		if s.Hash != "" {
			body["taskhash"] = s.Hash
		}
		if s.Taint != "" {
			body["taint"] = s.Taint
		}
		text, err := json.Marshal(body)
		must(err)
		bodies.Write(text)
	}
	return map[string]string{"signatures.txt": paths.String(), "signatures.zst": Squeezed(bodies.String(), 32<<20)}
}

// Squeezed packs a text with zstd in a window of a number of bytes.
func Squeezed(text string, window int) string {
	var out bytes.Buffer
	w, err := zstd.NewWriter(&out, zstd.WithWindowSize(window), zstd.WithZeroFrames(true))
	must(err)
	// What is written in two goes is packed without its length, as from a pipe.
	for _, part := range []string{text[:len(text)/2], text[len(text)/2:]} {
		_, err = w.Write([]byte(part))
		must(err)
		must(w.Flush())
	}
	must(w.Close())
	return out.String()
}
