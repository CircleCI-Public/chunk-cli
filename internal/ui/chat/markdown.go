package chat

import (
	"charm.land/glamour/v2/ansi"
	"charm.land/glamour/v2/styles"
)

// markdownStyle is glamour's own light or dark layout with every colour taken
// from the terminal's 16-colour palette.
func markdownStyle(dark bool) ansi.StyleConfig {
	s := styles.LightStyleConfig
	if dark {
		s = styles.DarkStyleConfig
	}
	ld := func(light, darkc string) *string {
		c := light
		if dark {
			c = darkc
		}
		return &c
	}
	hex := func(c string) *string { return &c }

	s.Document.Color = nil
	s.Heading.Color = ld("4", "3")
	s.H1.Color, s.H1.BackgroundColor = ld("15", "0"), ld("4", "3")
	s.H2.Color = ld("4", "3")
	s.H3.Color = ld("4", "3")
	s.H4.Color = ld("4", "3")
	s.H5.Color = ld("4", "3")
	s.H6.Color = hex("8")
	s.HorizontalRule.Color = hex("8")
	s.Link.Color = hex("8")
	s.LinkText.Color = hex("6")
	s.Image.Color = hex("5")
	s.ImageText.Color = hex("8")
	s.Code.Color, s.Code.BackgroundColor = hex("1"), nil
	s.Code.Prefix, s.Code.Suffix = "", ""
	s.CodeBlock.Color = nil

	// Hex values are chroma's terminal16 table, so each maps to its ANSI index.
	const (
		gray    = "#555555" // 8
		magenta = "#7f007f" // 5
		blue    = "#00007f" // 4
		cyan    = "#007f7f" // 6
		yellow  = "#7f7fe0" // 3
		red     = "#7f0000" // 1
		green   = "#007f00" // 2
	)
	c := func(h string) ansi.StylePrimitive { return ansi.StylePrimitive{Color: hex(h)} }
	bold := ansi.StylePrimitive{Bold: new(true)}
	s.CodeBlock.Chroma = &ansi.Chroma{
		Comment:             c(gray),
		GenericSubheading:   c(gray),
		CommentPreproc:      c(magenta),
		KeywordReserved:     c(magenta),
		KeywordNamespace:    c(magenta),
		NameConstant:        c(magenta),
		LiteralNumber:       c(magenta),
		Keyword:             c(blue),
		NameTag:             c(blue),
		KeywordType:         c(cyan),
		NameBuiltin:         c(cyan),
		NameAttribute:       c(cyan),
		LiteralStringEscape: c(cyan),
		NameDecorator:       c(yellow),
		NameException:       c(red),
		Error:               c(red),
		GenericDeleted:      c(red),
		NameFunction:        c(green),
		LiteralString:       c(green),
		GenericInserted:     c(green),
		NameClass:           bold,
		GenericStrong:       bold,
		GenericEmph:         ansi.StylePrimitive{Italic: new(true)},
	}
	return s
}
