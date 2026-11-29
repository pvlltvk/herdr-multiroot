package adapter

import "strings"

// ShellJoin quotes argv into one command line that POSIX shells and zsh split
// back into the same words.
func ShellJoin(argv []string) string {
	words := make([]string, len(argv))
	for i, a := range argv {
		words[i] = shellQuote(a)
	}
	return strings.Join(words, " ")
}

func shellQuote(s string) string {
	if s != "" && !strings.ContainsFunc(s, needsQuote) {
		return s
	}
	// fish reads \' and \\ as escapes even inside single quotes, so neither
	// is put inside them: each goes in double quotes, which every shell reads
	// the same way for these two.
	var b strings.Builder
	quoted := false
	for _, r := range s {
		if r == '\'' || r == '\\' {
			if quoted {
				b.WriteByte('\'')
				quoted = false
			}
			if r == '\'' {
				b.WriteString(`"'"`)
			} else {
				b.WriteString(`"\\"`)
			}
			continue
		}
		if !quoted {
			b.WriteByte('\'')
			quoted = true
		}
		b.WriteRune(r)
	}
	if quoted {
		b.WriteByte('\'')
	}
	if b.Len() == 0 {
		return "''"
	}
	return b.String()
}

func needsQuote(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return false
	}
	return !strings.ContainsRune("_-./=@%+:,", r)
}
