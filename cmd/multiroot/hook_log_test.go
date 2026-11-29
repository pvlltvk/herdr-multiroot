package main

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

var stampedLine = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z (.*)\n$`)

func TestLogHookf_WritesOneStampedLine_WhateverTheMessageHolds(t *testing.T) {
	tests := []struct {
		name string
		msg  string
		want string
	}{
		{"plain text, quotes and unicode letters", `claude: stored "сессия" für task 1`, `claude: stored "сессия" für task 1`},
		{"newline", "a\nb", `a\nb`},
		{"right-to-left override", "a" + string(rune(0x202e)) + "b", `a\u202eb`},
		{"line separator", "a" + string(rune(0x2028)) + "b", `a\u2028b`},
		{"invalid utf-8 byte", "a\x9bb", `a\x9bb`},
		{"c1 control as a raw byte", "a\xc2\x9bb", `a\u009bb`},
		{"zero width space", "a" + string(rune(0x200b)) + "b", `a\u200bb`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			logHookf(&buf, "%s", tt.msg)
			out := buf.String()
			if !utf8.ValidString(out) {
				t.Errorf("output %q is not valid UTF-8", out)
			}
			if strings.Count(out, "\n") != 1 {
				t.Errorf("output %q is not one line", out)
			}
			m := stampedLine.FindStringSubmatch(out)
			if m == nil {
				t.Fatalf("output %q has no timestamp prefix", out)
			}
			if m[1] != tt.want {
				t.Errorf("message = %q, want %q", m[1], tt.want)
			}
		})
	}
}
