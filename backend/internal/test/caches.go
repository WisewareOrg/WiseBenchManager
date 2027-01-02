package test

import (
	"fmt"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/boundary"
)

// Figure is a number of bytes as a test states it.
func Figure(bytes *int64) string {
	if bytes == nil {
		return "not known"
	}
	return fmt.Sprint(*bytes)
}

// Space is what is shown of the space in each build cache, by project and kind.
func Space(caches []boundary.Cache) map[string]string {
	out := map[string]string{}
	for _, c := range caches {
		text := fmt.Sprintf("holds %s, left %s", Figure(c.Bytes), Figure(c.Left))
		if c.Stale {
			text += ", out of date"
		} else if c.At != 0 {
			text += ", with a time that only an old figure has"
		}
		out[c.Project+" "+c.Kind] = text
	}
	return out
}
