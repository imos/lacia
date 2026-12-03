package task

import (
	"bytes"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
)

var materialMarkdown = goldmark.New(goldmark.WithExtensions(extension.GFM))
var materialDate = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}[:：]?$`)

const materialSpacingAdvice = "「いまの資料」の資料リンクのあいだに空行があります。空行を取って、項目を続けて書いてください。"

// An otherwise simple list is loose only when there is a blank line between
// items. Let the Markdown parser decide whether the entries form one list.
func materialListWarnings(body string) []Warning {
	const title = "いまの資料"
	if !strings.Contains(body, "## "+title) {
		return nil
	}
	source := []byte(body)
	doc := materialMarkdown.Parser().Parse(text.NewReader(source))
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		heading, ok := n.(*ast.Heading)
		if !ok || heading.Level != 2 || heading.Lines().Len() != 1 {
			continue
		}
		line := heading.Lines().At(0)
		if !bytes.Equal(bytes.TrimSpace(line.Value(source)), []byte(title)) {
			continue
		}
		list, ok := n.NextSibling().(*ast.List)
		if !ok || list.IsOrdered() || list.IsTight || list.ChildCount() < 2 {
			return nil
		}
		if following := list.NextSibling(); following != nil {
			section, ok := following.(*ast.Heading)
			if !ok || section.Level > 2 {
				return nil
			}
		}
		for item := list.FirstChild(); item != nil; item = item.NextSibling() {
			paragraph, ok := item.FirstChild().(*ast.Paragraph)
			if item.ChildCount() != 1 || !ok || paragraph.Lines().Len() != 1 {
				return nil
			}
			linkNode := paragraph.FirstChild()
			if date, ok := linkNode.(*ast.Text); ok && materialDate.Match(bytes.TrimSpace(date.Segment.Value(source))) {
				linkNode = linkNode.NextSibling()
			}
			link, ok := linkNode.(*ast.Link)
			if !ok || link.NextSibling() != nil || link.ChildCount() == 0 || len(link.Destination) == 0 {
				return nil
			}
		}
		return []Warning{{Message: materialSpacingAdvice}}
	}
	return nil
}
