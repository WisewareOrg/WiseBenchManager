package records

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/klauspost/compress/zstd"
)

const (
	// maxWindow is how far back the packed signatures may refer, and maxSigned how much of them is unpacked, in bytes.
	maxWindow = 32 << 20
	maxSigned = 512 << 20
)

// Signature is what a task was made from. Hash is BitBake's own of all of that, and Out its unified one, which stays when
// the output is the same as before. Inputs has a digest of each variable and file, and Needs the tasks whose output it takes.
type Signature struct {
	Hash   string            `json:"hash"`
	Out    string            `json:"out"`
	Needs  []Task            `json:"needs"`
	Inputs map[string]string `json:"inputs"`
}

// Signatures are those of the tasks of a build; nil when they were not recorded.
type Signatures map[Task]Signature

// written is what is read of a signature file, as BitBake writes it.
type written struct {
	Task      string                     `json:"task"`
	Hash      string                     `json:"taskhash"`
	Out       string                     `json:"unihash"`
	Needs     []Task                     `json:"runtaskdeps"`
	Variables map[string]json.RawMessage `json:"varvals"`
	Files     []file                     `json:"file_checksum_values"`
	// Taint is there when the task was made to run again by hand.
	Taint json.RawMessage `json:"taint"`
}

// file is a file that a task was made from. BitBake writes it as a pair.
type file struct {
	Name     string
	Checksum json.RawMessage
}

// UnmarshalJSON reads the pair.
func (f *file) UnmarshalJSON(text []byte) error {
	return json.Unmarshal(text, &[]any{&f.Name, &f.Checksum})
}

// Signatures are those that a run kept of a build; nil when it kept none. They are in two files: `signatures.txt` lists the
// path of each of BitBake's signature files, and `signatures.zst` has what these hold, in that order. Two that are damaged,
// or do not fit each other, give an error.
func (f Files) Signatures() (Signatures, error) {
	var out Signatures
	unpacked, err := zstd.NewReader(strings.NewReader(f["signatures.zst"]),
		zstd.WithDecoderMaxWindow(maxWindow), zstd.WithDecoderConcurrency(1))
	if err == nil {
		defer unpacked.Close()
		paths := strings.FieldsFunc(f["signatures.txt"], func(r rune) bool { return r == '\n' })
		out, err = distilled(paths, io.LimitReader(unpacked, maxSigned))
	}
	if err != nil {
		return nil, fmt.Errorf("the signatures cannot be read: %w", err)
	}
	return out, nil
}

// distilled is what is kept of the signatures at some paths, which are in text one after the other; nil when there are none.
func distilled(paths []string, text io.Reader) (Signatures, error) {
	var out Signatures
	all, names := json.NewDecoder(text), map[string]string{}
	for _, at := range paths {
		var w written
		if err := all.Decode(&w); err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
		t := named(at)
		if _, twice := out[t]; twice || t.Software == "" || w.Task != "do_"+t.Step || w.Hash == "" {
			return nil, fmt.Errorf("%s does not fit its signature, or is not the only one of its step", at)
		}
		if out == nil {
			out = Signatures{}
		}
		out[t] = Signature{Hash: w.Hash, Out: w.Out, Needs: w.Needs, Inputs: w.inputs(names)}
	}
	if err := all.Decode(&json.RawMessage{}); !errors.Is(err, io.EOF) {
		return nil, errors.Join(errors.New("there is more than what the list names"), err)
	}
	return out, nil
}

// shared is how a signature file of gcc's source is called, which several recipes share.
var shared = regexp.MustCompile(`^gcc-(.+)-r[^-]*$`)

// named is the task that a path names, `<software>/<version>.do_<step>.sigdata.<hash>`. Its software is empty when the path
// names none.
func named(at string) Task {
	folder, file := path.Split(at)
	version, rest, _ := strings.Cut(file, ".do_")
	step, _, _ := strings.Cut(rest, ".sigdata.")
	software := strings.TrimPrefix(path.Base(folder), ".")
	if software == "work-shared" {
		software = ""
		if m := shared.FindStringSubmatch(version); m != nil {
			software = "gcc-source-" + m[1]
		}
	}
	return Task{Software: software, Step: step}
}

// inputs are a digest of each variable, of each file and of the taint. Values under one name have one digest together. Names
// holds each name once, since most tasks have the same.
func (w written) inputs(names map[string]string) map[string]string {
	values := make(map[string][]string, len(w.Variables)+len(w.Files))
	for name, value := range w.Variables {
		values[name] = []string{string(value)}
	}
	for _, f := range w.Files {
		values[f.Name] = append(values[f.Name], string(f.Checksum))
	}
	if w.Taint != nil {
		values["taint"] = append(values["taint"], string(w.Taint))
	}
	out := make(map[string]string, len(values))
	for name, all := range values {
		if _, known := names[name]; !known {
			names[name] = name
		}
		slices.Sort(all)
		sum := sha256.Sum256([]byte(strings.Join(all, "\n")))
		out[names[name]] = hex.EncodeToString(sum[:4])
	}
	return out
}
