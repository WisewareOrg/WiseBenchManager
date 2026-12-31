// Package words names things as the pages show them.
package words

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Capital is the text with its first letter in upper case.
func Capital(s string) string {
	first, size := utf8.DecodeRuneInString(s)
	if size == 0 {
		return s
	}
	return string(unicode.ToUpper(first)) + s[size:]
}

// Plural is a count and its noun.
func Plural(n int, word string) string {
	if n != 1 {
		word += "s"
	}
	return grouped(n) + " " + word
}

// grouped writes a number with its thousands apart.
func grouped(n int) string {
	if n < 1000 {
		return fmt.Sprint(n)
	}
	return fmt.Sprintf("%s,%03d", grouped(n/1000), n%1000)
}

// Name makes the name of a test or a directory readable: test_dry_run is "Dry run".
func Name(s string) string {
	return Capital(strings.ReplaceAll(strings.TrimPrefix(s, "test_"), "_", " "))
}

// Test is `path/test_a.py::TestC::test_d_e[TAG]` as the suite "A", the name "D e" and the tag.
func Test(id string) (suite, name string, tag *string) {
	if i := strings.IndexByte(id, '['); i >= 0 && strings.HasSuffix(id, "]") {
		id, tag = id[:i], new(id[i+1:len(id)-1])
	}
	file, _, _ := strings.Cut(id, "::")
	return Name(strings.TrimSuffix(file[strings.LastIndex(file, "/")+1:], ".py")), Name(id[strings.LastIndex(id, ":")+1:]), tag
}

var (
	pytestAt = regexp.MustCompile(`\bpytest\b((?:\s+\S+)*)`)
	// takesValue are pytest's short options whose value is a word of its own.
	takesValue = []string{"-c", "-k", "-m", "-n", "-o", "-p", "-r", "-W"}
	inParens   = regexp.MustCompile(` \(.*\)$`)
	notASlug   = regexp.MustCompile(`[^a-z0-9]+`)
)

// Suite is the directory a command points pytest at; empty when it runs no pytest or names none.
func Suite(command string) string {
	m := pytestAt.FindStringSubmatch(command)
	if m == nil {
		return ""
	}
	before := ""
	for word := range strings.FieldsSeq(m[1]) {
		if !strings.HasPrefix(word, "-") && !slices.Contains(takesValue, before) {
			word = strings.TrimSuffix(word, "/")
			return word[strings.LastIndex(word, "/")+1:]
		}
		before = word
	}
	return ""
}

// Command is a command as the pages name it: what follows a wrapper's last ` -- `, and a pytest run by its directory.
func Command(command string) string {
	if i := strings.LastIndex(command, " -- "); i >= 0 {
		command = command[i+len(" -- "):]
	}
	if suite := Suite(command); suite != "" {
		return Name(suite)
	}
	return command
}

// Stage is `image (board-a)` as "Image".
func Stage(name string) string { return Capital(inParens.ReplaceAllString(name, "")) }

// Slug is a name fit for an address.
func Slug(name string) string {
	return strings.Trim(notASlug.ReplaceAllString(strings.ToLower(name), "_"), "_")
}
