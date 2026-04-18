package main

import (
	"fmt"
	"sort"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"
	gemtext "github.com/mcecode/gemtext-parser"
)

type TagNode struct {
	Name     string
	Path     string
	Children []*TagNode
	DocIDs   []int
}

func buildTagTree(docs []Document) *TagNode {
	root := &TagNode{Name: "Tags", Path: ""}

	for _, doc := range docs {
		for _, fullTag := range doc.Tags {
			parts := strings.Split(fullTag, "/")
			current := root
			path := ""
			for _, part := range parts {
				if path == "" {
					path = part
				} else {
					path = path + "/" + part
				}

				var found *TagNode
				for _, child := range current.Children {
					if child.Name == part {
						found = child
						break
					}
				}

				if found == nil {
					found = &TagNode{Name: part, Path: path}
					current.Children = append(current.Children, found)
				}
				current = found
			}
			current.DocIDs = append(current.DocIDs, doc.ID)
		}
	}

	sortTree(root)
	return root
}

func sortTree(node *TagNode) {
	sort.Slice(node.Children, func(i, j int) bool {
		return node.Children[i].Name < node.Children[j].Name
	})
	for _, child := range node.Children {
		sortTree(child)
	}
}

func main() {
	myApp := app.New()
	myWindow := myApp.NewWindow("Mipzda - I2P Gemini Portal")
	myWindow.Resize(fyne.NewSize(800, 600))

	docs := GetHardcodedDocuments()
	tagRoot := buildTagTree(docs)

	// UI Components
	docView := container.NewVBox()
	docScroll := container.NewVScroll(docView)

	docList := widget.NewList(
		func() int { return 0 },
		func() fyne.CanvasObject { return widget.NewLabel("") },
		func(id widget.ListItemID, obj fyne.CanvasObject) {},
	)

	var filteredDocs []Document
	updateDocList := func(tagPath string) {
		filteredDocs = nil
		seen := make(map[int]bool)
		
		var findDocs func(n *TagNode)
		findDocs = func(n *TagNode) {
			for _, id := range n.DocIDs {
				if !seen[id] {
					filteredDocs = append(filteredDocs, docs[id])
					seen[id] = true
				}
			}
			for _, child := range n.Children {
				findDocs(child)
			}
		}

		// Find the node for the path
		current := tagRoot
		if tagPath != "" {
			parts := strings.Split(tagPath, "/")
			for _, part := range parts {
				var found *TagNode
				for _, child := range current.Children {
					if child.Name == part {
						found = child
						break
					}
				}
				if found != nil {
					current = found
				} else {
					break
				}
			}
		}
		
		findDocs(current)
		
		docList.Length = func() int { return len(filteredDocs) }
		docList.UpdateItem = func(id widget.ListItemID, obj fyne.CanvasObject) {
			doc := filteredDocs[id]
			obj.(*widget.Label).SetText(doc.Title)
		}
		docList.Refresh()
	}

	docList.OnSelected = func(id widget.ListItemID) {
		renderDocument(filteredDocs[id], docView)
	}

	// Tag Explorer
	tree := widget.NewTree(
		func(id string) []string {
			node := findNode(tagRoot, id)
			if node == nil {
				return nil
			}
			var children []string
			for _, c := range node.Children {
				children = append(children, c.Path)
			}
			return children
		},
		func(id string) bool {
			node := findNode(tagRoot, id)
			return node != nil && len(node.Children) > 0
		},
		func(branch bool) fyne.CanvasObject {
			return widget.NewLabel("")
		},
		func(id string, branch bool, obj fyne.CanvasObject) {
			node := findNode(tagRoot, id)
			if node != nil {
				obj.(*widget.Label).SetText(node.Name)
			}
		},
	)
	tree.OnSelected = func(id string) {
		updateDocList(id)
	}

	// Search bar for tags
	searchEntry := widget.NewEntry()
	searchEntry.SetPlaceHolder("Search tags...")
	searchEntry.OnChanged = func(s string) {
		// Simple filter logic could go here
	}

	left := container.NewBorder(searchEntry, nil, nil, nil, tree)
	right := container.NewHSplit(docList, docScroll)
	right.SetOffset(0.3)

	split := container.NewHSplit(left, right)
	split.SetOffset(0.3)

	myWindow.SetContent(split)

	// Initial load
	updateDocList("")
	
	myWindow.ShowAndRun()
}

func findNode(root *TagNode, path string) *TagNode {
	if path == "" {
		return root
	}
	parts := strings.Split(path, "/")
	current := root
	for _, part := range parts {
		var found *TagNode
		for _, child := range current.Children {
			if child.Name == part {
				found = child
				break
			}
		}
		if found == nil {
			return nil
		}
		current = found
	}
	return current
}

func renderDocument(doc Document, docView *fyne.Container) {
	docView.Objects = nil
	
	inPreformat := false
	var preformatBuffer []string

	flushPreformat := func() {
		if len(preformatBuffer) > 0 {
			block := strings.Join(preformatBuffer, "\n")
			label := widget.NewLabel(block)
			label.TextStyle = fyne.TextStyle{Monospace: true}
			// Use a scrollable container so long lines don't break layout
			scroll := container.NewHScroll(label)
			docView.Add(scroll)
			preformatBuffer = nil
		}
	}

	for _, elem := range doc.Parsed {
		// Handle Preformatted Text State
		if inPreformat {
			if elem.Type() == gemtext.ElementTypes.PreformatToggle() {
				inPreformat = false
				flushPreformat()
			} else if elem.Type() == gemtext.ElementTypes.Text() {
				t := elem.(gemtext.Text)
				preformatBuffer = append(preformatBuffer, t.Text())
			} else {
				// The parser technically shouldn't yield other types inside preformat,
				// but if it does, treat their raw text representation as preformat.
				// For safety, let's just append the string.
				preformatBuffer = append(preformatBuffer, fmt.Sprintf("%v", elem))
			}
			continue
		}

		if elem.Type() == gemtext.ElementTypes.PreformatToggle() {
			inPreformat = true
			continue
		}

		if elem.Type() == gemtext.ElementTypes.Heading() {
			h := elem.(gemtext.Heading)
			level := widget.RichTextStyleHeading
			if h.Level() == gemtext.HeadingLevels.SubHeading() {
				level = widget.RichTextStyleSubHeading
			} else if h.Level() == gemtext.HeadingLevels.SubSubHeading() {
				level = widget.RichTextStyleStrong // Fyne lacks a specific H3, Strong/Bold is good
			}
			
			rt := widget.NewRichText(&widget.TextSegment{
				Style: level,
				Text:  h.Text(),
			})
			docView.Add(rt)
			
		} else if elem.Type() == gemtext.ElementTypes.List() {
			l := elem.(gemtext.List)
			docView.Add(widget.NewLabel(" • " + l.Text()))
			
		} else if elem.Type() == gemtext.ElementTypes.Link() {
			l := elem.(gemtext.Link)
			name := l.Text()
			if name == "" {
				name = l.URL()
			}
			btn := widget.NewButton("=> "+name, func() {
				fmt.Println("Link clicked:", l.URL())
			})
			btn.Alignment = widget.ButtonAlignLeading
			docView.Add(btn)
			
		} else if elem.Type() == gemtext.ElementTypes.Quote() {
			q := elem.(gemtext.Quote)
			label := widget.NewLabel(q.Text())
			label.TextStyle = fyne.TextStyle{Italic: true}
			// Add a simple visual indent
			padded := container.New(
				layout.NewPaddedLayout(),
				label,
			)
			docView.Add(padded)
			
		} else if elem.Type() == gemtext.ElementTypes.Text() {
			t := elem.(gemtext.Text)
			// Empty text lines in Gemtext act as vertical spacing
			if t.Text() == "" {
				docView.Add(widget.NewLabel(""))
			} else {
				label := widget.NewLabel(t.Text())
				label.Wrapping = fyne.TextWrapWord
				docView.Add(label)
			}
		} else {
			if t, ok := elem.(gemtext.Text); ok {
				label := widget.NewLabel(t.Text())
				label.Wrapping = fyne.TextWrapWord
				docView.Add(label)
			}
		}
	}
	
	// If the document ends while still in a preformat block (malformed)
	if inPreformat {
		flushPreformat()
	}
	
	docView.Refresh()
}
