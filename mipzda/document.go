package main

import (
	"strings"

	gemtext "github.com/mcecode/gemtext-parser"
)

type Document struct {
	ID       int
	Title    string
	Synopsis string
	Tags     []string
	Content  string
	Parsed   []gemtext.Element // We will extract the elements from ASL.Visit
}

func ParseGemtext(content string) Document {
	doc := Document{Content: content}

	// Parse the Gemtext using the library
	asl := gemtext.Parse(content)

	var elements []gemtext.Element
	asl.Visit(func(e gemtext.Element) {
		elements = append(elements, e)
	})
	doc.Parsed = elements

	foundTitle := false
	foundSynopsis := false
	var lastHLineIdx int = -1

	// First pass: find Title, Synopsis, and track the last Header index
	for i, elem := range elements {
		if elem.Type() == gemtext.ElementTypes.Heading() {
			h := elem.(gemtext.Heading)
			// Level 1 heading
			if h.Level() == gemtext.HeadingLevels.Heading() && !foundTitle {
				doc.Title = h.Text()
				foundTitle = true
			}
			lastHLineIdx = i
		} else if elem.Type() == gemtext.ElementTypes.Text() {
			t := elem.(gemtext.Text)
			if !foundSynopsis && strings.TrimSpace(t.Text()) != "" {
				doc.Synopsis = t.Text()
				foundSynopsis = true
			}
		}
	}

	// Second pass: extract tags from the bulleted list following the last header
	if lastHLineIdx != -1 && lastHLineIdx+1 < len(elements) {
		for i := lastHLineIdx + 1; i < len(elements); i++ {
			elem := elements[i]
			if elem.Type() == gemtext.ElementTypes.List() {
				l := elem.(gemtext.List)
				doc.Tags = append(doc.Tags, l.Text())
			} else if elem.Type() == gemtext.ElementTypes.Text() {
				t := elem.(gemtext.Text)
				if strings.TrimSpace(t.Text()) == "" {
					continue // Ignore empty text lines within the list area
				}
				// Break if we hit non-empty text
				goto TagExtractionDone
			} else if elem.Type() == gemtext.ElementTypes.Heading() {
				goto TagExtractionDone
			} else {
				goto TagExtractionDone
			}
		}
	}
TagExtractionDone:

	if doc.Title == "" {
		doc.Title = "Untitled"
	}

	return doc
}

var ExampleDocuments = []string{
	`# Welcome to Mipzda
Mipzda is your personal portal into the Gemini space over I2P. This document serves as a brief introduction.

It is designed to be lightweight and secure.

## Features
* I2P SAM integration
* Gemtext rendering
* Hierarchical tagging

# Metadata
* Projects/Mipzda/Intro
* Documentation/UserGuide`,

	`# Gemini Protocol
The Gemini protocol is a new internet protocol which is heavier than gopher but lighter than HTTP.

It uses a simple text format called Gemtext.

### Technical Details
Gemtext files have a .gmi extension.

# Tags
* Tech/Protocols/Gemini
* Knowledge/Internet`,

	`# I2P (Invisible Internet Project)
I2P is a universal anonymous network layer. All communication is end-to-end encrypted and anonymous.

It uses "garlic routing" to protect your privacy.

# Navigation
* Tech/Networks/I2P
* Knowledge/Privacy`,
}

func GetHardcodedDocuments() []Document {
	docs := make([]Document, len(ExampleDocuments))
	for i, content := range ExampleDocuments {
		docs[i] = ParseGemtext(content)
		docs[i].ID = i
	}
	return docs
}
