package mipzda

import (
	gemtext "github.com/mcecode/gemtext-parser"
)

// Line type constants returned by Line.Type().
const (
	LineText  = "text"
	LineH1    = "h1"
	LineH2    = "h2"
	LineH3    = "h3"
	LineLink  = "link"
	LineList  = "list"
	LineQuote = "quote"
	LinePre   = "pre"
)

// Line is a single parsed Gemtext element. The fields are read via accessor
// methods so that gomobile bind can expose them to Kotlin without needing to
// export struct fields directly.
type Line struct {
	lineType string
	text     string
	url      string
}

// Type returns the line type (one of the Line* constants).
func (l *Line) Type() string { return l.lineType }

// Text returns the display text of the line.
func (l *Line) Text() string { return l.text }

// URL returns the destination URL for link lines; empty for all other types.
func (l *Line) URL() string { return l.url }

// Document is the parsed result of a Gemini page. Kotlin iterates it via
// Len() / Get(i) rather than a slice, because gomobile bind does not support
// returning slices of pointer types across the Java boundary.
type Document struct {
	title string
	lines []*Line
}

// Title returns the document title extracted from the first H1 heading,
// or "Untitled" if no H1 heading is present.
func (d *Document) Title() string { return d.title }

// Len returns the total number of parsed lines.
func (d *Document) Len() int { return len(d.lines) }

// Get returns the i-th parsed line, or nil if i is out of range.
func (d *Document) Get(i int) *Line {
	if i < 0 || i >= len(d.lines) {
		return nil
	}
	return d.lines[i]
}

// parseGemtext parses raw Gemtext content into a Document.
// It is unexported because it is only called from within the package; the
// public API entry point is Client.FetchDocument.
func parseGemtext(content string) *Document {
	doc := &Document{}
	asl := gemtext.Parse(content)

	var elements []gemtext.Element
	asl.Visit(func(e gemtext.Element) {
		elements = append(elements, e)
	})

	inPreformat := false
	foundTitle := false

	for _, elem := range elements {
		switch {

		case elem.Type() == gemtext.ElementTypes.PreformatToggle():
			inPreformat = !inPreformat

		case inPreformat:
			// Emit each line inside a preformat block as a LinePre entry.
			if elem.Type() == gemtext.ElementTypes.Text() {
				t := elem.(gemtext.Text)
				doc.lines = append(doc.lines, &Line{lineType: LinePre, text: t.Text()})
			}

		case elem.Type() == gemtext.ElementTypes.Heading():
			h := elem.(gemtext.Heading)
			lt := LineH1
			if h.Level() == gemtext.HeadingLevels.SubHeading() {
				lt = LineH2
			} else if h.Level() == gemtext.HeadingLevels.SubSubHeading() {
				lt = LineH3
			}
			if lt == LineH1 && !foundTitle {
				doc.title = h.Text()
				foundTitle = true
			}
			doc.lines = append(doc.lines, &Line{lineType: lt, text: h.Text()})

		case elem.Type() == gemtext.ElementTypes.Link():
			l := elem.(gemtext.Link)
			name := l.Text()
			if name == "" {
				name = l.URL()
			}
			doc.lines = append(doc.lines, &Line{lineType: LineLink, text: name, url: l.URL()})

		case elem.Type() == gemtext.ElementTypes.List():
			l := elem.(gemtext.List)
			doc.lines = append(doc.lines, &Line{lineType: LineList, text: l.Text()})

		case elem.Type() == gemtext.ElementTypes.Quote():
			q := elem.(gemtext.Quote)
			doc.lines = append(doc.lines, &Line{lineType: LineQuote, text: q.Text()})

		case elem.Type() == gemtext.ElementTypes.Text():
			t := elem.(gemtext.Text)
			doc.lines = append(doc.lines, &Line{lineType: LineText, text: t.Text()})
		}
	}

	if doc.title == "" {
		doc.title = "Untitled"
	}
	return doc
}
