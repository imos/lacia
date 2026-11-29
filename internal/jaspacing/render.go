package jaspacing

import (
	"bytes"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

func rendersLike(source []byte, edits []Edit, want []byte) (bool, error) {
	if len(edits) == 0 {
		return true, nil
	}
	changed := apply(source, edits)
	got, err := renderSignature(changed, markdown.Parser().Parse(text.NewReader(changed)))
	return bytes.Equal(got, want), err
}

func renderSignature(source []byte, root ast.Node) ([]byte, error) {
	var out bytes.Buffer
	if err := markdown.Renderer().Render(&out, source, root); err != nil {
		return nil, err
	}
	return htmlSignature(out.Bytes()), nil
}

// HTML tags, their attributes and code stay byte-exact. Only ordinary
// rendered text can differ in the amount of horizontal space.
func htmlSignature(html []byte) []byte {
	out := make([]byte, 0, len(html))
	inCode := false
	for len(html) > 0 {
		prose, tag, found := bytes.Cut(html, []byte("<"))
		if inCode {
			out = append(out, prose...)
		} else {
			for _, b := range prose {
				if b != ' ' {
					out = append(out, b)
				}
			}
		}
		if !found {
			break
		}
		tags, tail, found := bytes.Cut(tag, []byte(">"))
		if !found {
			out = append(out, '<')
			out = append(out, tag...)
			break
		}
		if bytes.Equal(tags, []byte("code")) || bytes.HasPrefix(tags, []byte("code ")) {
			inCode = true
		} else if bytes.Equal(tags, []byte("/code")) {
			inCode = false
		}
		out = append(out, '<')
		out = append(out, tags...)
		out = append(out, '>')
		html = tail
	}
	return out
}
