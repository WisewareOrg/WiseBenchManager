package runs

import (
	"fmt"
	"regexp"
	"strings"
)

func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func plural(n int, word string) string {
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

func percent(part, whole int) float64 {
	if whole == 0 {
		return 0
	}
	return float64(part) / float64(whole) * 100
}

// words makes a test's or a directory's name readable.
func words(s string) string {
	return capital(strings.ReplaceAll(strings.TrimPrefix(s, "test_"), "_", " "))
}

// testName is `path/test_a.py::TestC::test_d_e[TAG]` as the name "D e" and the tag.
func testName(id string) (name string, tag *string) {
	path := id
	if i := strings.IndexByte(id, '['); i >= 0 && strings.HasSuffix(id, "]") {
		path, tag = id[:i], new(id[i+1:len(id)-1])
	}
	return words(path[strings.LastIndex(path, ":")+1:]), tag
}

var (
	pytestAt = regexp.MustCompile(`\bpytest\b((?:\s+\S+)*)`)
	inParens = regexp.MustCompile(` \(.*\)$`)
	notASlug = regexp.MustCompile(`[^a-z0-9]+`)
)

// suiteOf is the directory a command points pytest at; empty when it runs no pytest or names none.
func suiteOf(command string) string {
	m := pytestAt.FindStringSubmatch(command)
	if m == nil {
		return ""
	}
	for word := range strings.FieldsSeq(m[1]) {
		if !strings.HasPrefix(word, "-") {
			word = strings.TrimSuffix(word, "/")
			return word[strings.LastIndex(word, "/")+1:]
		}
	}
	return ""
}

// stepName is a command as the pages name it: what follows a wrapper's last ` -- `, and a pytest run by its directory.
func stepName(command string) string {
	if i := strings.LastIndex(command, " -- "); i >= 0 {
		command = command[i+len(" -- "):]
	}
	if suite := suiteOf(command); suite != "" {
		return words(suite)
	}
	return command
}

// stageLabel is `image (board-a)` as "Image".
func stageLabel(name string) string { return capital(inParens.ReplaceAllString(name, "")) }

func slug(name string) string {
	if s := strings.Trim(notASlug.ReplaceAllString(strings.ToLower(name), "_"), "_"); s != "" {
		return s
	}
	return "stage"
}
