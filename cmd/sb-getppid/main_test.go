package main

import (
	"bytes"
	"strings"
	"testing"
)

// serve makes its calls only after the probe line, then answers once and drains its input.
func TestServe(t *testing.T) {
	var out bytes.Buffer
	calls := 0
	if err := serve(strings.NewReader("go\nmore input\n"), &out, 5, func() {
		if out.Len() != 0 {
			t.Error("a call after the answer")
		}
		calls++
	}); err != nil {
		t.Fatal(err)
	}
	if calls != 5 || out.String() != "SB_OK\n" {
		t.Fatalf("%d calls, output %q", calls, out.String())
	}
	if err := serve(strings.NewReader("no newline"), &out, 5, func() { t.Error("a call before the probe line") }); err == nil {
		t.Fatal("no probe line, no error")
	}
}
