package test

import (
	"fmt"
	"log"
	"os"
	"reflect"
	"strings"
	"sync"
)

// Same fails the test unless what it got is what it wants.
func Same(t T, what string, got, want any) {
	t.Helper()
	if reflect.DeepEqual(got, want) {
		return
	}
	form := "%+v"
	if fmt.Sprintf(form, got) == fmt.Sprintf(form, want) {
		form = "%#v" // an empty list and none at all
	}
	t.Errorf("%s:\n got "+form+"\nwant "+form, what, got, want)
}

// Text is what several goroutines write and a test then reads.
type Text struct {
	mu  sync.Mutex
	all strings.Builder
}

// Write adds to the text.
func (x *Text) Write(more []byte) (int, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.all.Write(more)
}

// String is all that was written.
func (x *Text) String() string {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.all.String()
}

// Logged is what is logged from now to the end of the test.
func Logged(t T) *Text {
	t.Helper()
	out := &Text{}
	log.SetOutput(out)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return out
}
