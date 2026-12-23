package plan

import (
	"regexp"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

// tokenStyles maps chroma token types to ANSI-16 styles.
func (m Model) tokenStyles() map[chroma.TokenType]lipgloss.Style {
	c := func(n string) lipgloss.Style { return m.style(m.hue(n, n)) }
	return map[chroma.TokenType]lipgloss.Style{
		chroma.Comment:             c("8"),
		chroma.GenericSubheading:   c("8"),
		chroma.CommentPreproc:      c("5"),
		chroma.KeywordReserved:     c("5"),
		chroma.KeywordNamespace:    c("5"),
		chroma.NameConstant:        c("5"),
		chroma.LiteralNumber:       c("5"),
		chroma.Keyword:             c("4"),
		chroma.NameTag:             c("4"),
		chroma.KeywordType:         c("6"),
		chroma.NameBuiltin:         c("6"),
		chroma.NameAttribute:       c("6"),
		chroma.LiteralStringEscape: c("6"),
		chroma.NameDecorator:       c("3"),
		chroma.NameException:       c("1"),
		chroma.Error:               c("1"),
		chroma.GenericDeleted:      c("1"),
		chroma.NameFunction:        c("2"),
		chroma.LiteralString:       c("2"),
		chroma.GenericInserted:     c("2"),
		chroma.NameClass:           lipgloss.NewStyle().Bold(true),
		chroma.GenericStrong:       lipgloss.NewStyle().Bold(true),
		chroma.GenericEmph:         lipgloss.NewStyle().Italic(true),
	}
}

func lookup(styles map[chroma.TokenType]lipgloss.Style, t chroma.TokenType) (lipgloss.Style, bool) {
	for ; t != 0; t = t.Parent() {
		if s, ok := styles[t]; ok {
			return s, true
		}
	}
	return lipgloss.Style{}, false
}

func blank(lines []string) bool {
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			return false
		}
	}
	return true
}

var sgrRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// carryStyle reopens, at the start of each wrapped part, the style still open
// at the end of the part before it: ansi.Hardwrap breaks a line without
// closing or reopening styles, so each row must carry its own.
func carryStyle(parts []string) []string {
	for i := 1; i < len(parts); i++ {
		seqs := sgrRe.FindAllString(parts[i-1], -1)
		if len(seqs) == 0 {
			continue
		}
		if last := seqs[len(seqs)-1]; last != "\x1b[m" && last != "\x1b[0m" {
			parts[i] = last + parts[i]
		}
	}
	return parts
}

func expandTabs(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = strings.ReplaceAll(l, "\t", "    ")
	}
	return out
}

func (m Model) highlight(lang string, code []string) []string {
	plain := expandTabs(code)
	lexer := lexers.Get(lang)
	if lexer == nil {
		return plain
	}
	it, err := chroma.Coalesce(lexer).Tokenise(nil, strings.Join(code, "\n"))
	if err != nil {
		return plain
	}
	lines := chroma.SplitTokensIntoLines(it.Tokens())
	// chroma drops a trailing empty line: pad with "" when only blank source lines are missing.
	if len(lines) < len(code) && blank(code[len(lines):]) {
		for len(lines) < len(code) {
			lines = append(lines, nil)
		}
	}
	if len(lines) != len(code) {
		return plain
	}
	styles := m.tokenStyles()
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		var b strings.Builder
		for _, tok := range line {
			v := strings.TrimRight(strings.ReplaceAll(tok.Value, "\t", "    "), "\n")
			if s, ok := lookup(styles, tok.Type); ok {
				v = s.Render(v)
			}
			b.WriteString(v)
		}
		out = append(out, b.String())
	}
	return out
}
