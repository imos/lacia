// Package jaspacing removes spaces beside Japanese prose while protecting the
// Markdown syntax and the contents of code, quotes and links.
package jaspacing

import (
	"bytes"
	"errors"
	"regexp"
	"slices"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
)

// Edit identifies a removable span of ASCII spaces in the source, with a
// one-based line number. Start and End are byte offsets.
type Edit struct {
	Start int
	End   int
	Line  int
}

var markdown = goldmark.New(goldmark.WithExtensions(extension.GFM))

var errStructure = errors.New("Markdownの構造や参照先が変わるため、書き換えません")

// NormalizeMarkdown returns the source with verified edits applied. It
// returns the original bytes on error.
func NormalizeMarkdown(source []byte) ([]byte, error) {
	edits, err := MarkdownEdits(source)
	if err != nil {
		return source, err
	}
	return apply(source, edits), nil
}

// MarkdownEdits returns only edits that preserve the rendered HTML structure.
func MarkdownEdits(source []byte) ([]Edit, error) {
	offset := frontMatterEnd(source)
	body := source[offset:]
	root := markdown.Parser().Parse(text.NewReader(body))
	normal, delicate := markdownCandidates(body, root)
	if len(normal)+len(delicate) == 0 {
		return nil, nil
	}

	want, err := renderSignature(body, root)
	if err != nil {
		return nil, err
	}
	all := mergeEdits(normal, delicate)
	if match, err := rendersLike(body, all, want); err != nil {
		return nil, err
	} else if match {
		return withSourceOffsets(source, offset, all), nil
	}

	if match, err := rendersLike(body, normal, want); err != nil {
		return nil, err
	} else if !match {
		return nil, errStructure
	}

	// Removing spaces beside emphasis can change which delimiters are
	// paired. Preserve just those spaces that are needed for the pairing.
	for _, candidate := range delicate {
		proposed := mergeEdits(normal, []Edit{candidate})
		match, err := rendersLike(body, proposed, want)
		if err != nil {
			return nil, err
		}
		if match {
			normal = proposed
		}
	}
	return withSourceOffsets(source, offset, normal), nil
}

func mergeEdits(first, second []Edit) []Edit {
	out := append(slices.Clone(first), second...)
	slices.SortFunc(out, func(a, b Edit) int { return a.Start - b.Start })
	return slices.Compact(out)
}

func withSourceOffsets(source []byte, offset int, edits []Edit) []Edit {
	line, previous := 1+bytes.Count(source[:offset], []byte("\n")), offset
	for i := range edits {
		edit := &edits[i]
		edit.Start += offset
		edit.End += offset
		line += bytes.Count(source[previous:edit.Start], []byte("\n"))
		previous = edit.End
		edit.Line = line
	}
	return edits
}

func apply(source []byte, edits []Edit) []byte {
	if len(edits) == 0 {
		return source
	}
	out := make([]byte, 0, len(source))
	previous := 0
	for _, edit := range edits {
		out = append(out, source[previous:edit.Start]...)
		previous = edit.End
	}
	return append(out, source[previous:]...)
}

func frontMatterEnd(source []byte) int {
	head, body, found := bytes.Cut(source, []byte("\n"))
	head = bytes.TrimPrefix(head, []byte("\xef\xbb\xbf"))
	if !found || !bytes.Equal(bytes.TrimSuffix(head, []byte("\r")), []byte("---")) {
		return 0
	}
	for len(body) > 0 {
		line, rest, _ := bytes.Cut(body, []byte("\n"))
		line = bytes.TrimSuffix(line, []byte("\r"))
		if bytes.Equal(line, []byte("---")) || bytes.Equal(line, []byte("...")) {
			return len(source) - len(rest)
		}
		body = rest
	}
	return 0
}

func markdownCandidates(body []byte, root ast.Node) (normal, delicate []Edit) {
	protected, urlBoundary := protectedBytes(body)
	_ = ast.Walk(root, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch node := node.(type) {
		case *ast.Blockquote, *ast.CodeSpan:
			return ast.WalkSkipChildren, nil
		case *ast.Text:
			for _, edit := range textEdits(body, protected, node.Segment.Start, node.Segment.Stop) {
				if delimiter(body[edit.Start-1]) || delimiter(body[edit.End]) || urlBoundary[edit.End] {
					delicate = append(delicate, edit)
				} else {
					normal = append(normal, edit)
				}
			}
		}
		return ast.WalkContinue, nil
	})
	return normal, delicate
}

func textEdits(body []byte, protected []bool, start, stop int) []Edit {
	var edits []Edit
	for i := start; i < stop; {
		if body[i] != ' ' {
			i++
			continue
		}
		j := i
		for i < stop && body[i] == ' ' {
			i++
		}
		if j == 0 || i == len(body) || body[j-1] == ' ' || body[i] == ' ' || slices.Contains(protected[j:i], true) {
			continue
		}
		left, _ := utf8.DecodeLastRune(body[:j])
		right, _ := utf8.DecodeRune(body[i:])
		if spacingBoundary(left, right) {
			edits = append(edits, Edit{Start: j, End: i})
		}
	}
	return edits
}

func spacingBoundary(left, right rune) bool {
	return japanese(left) && asciiProse(right) || asciiProse(left) && japanese(right)
}

func japanese(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) ||
		r >= '！' && r <= '～' && unicode.IsPunct(r) ||
		r >= '、' && r <= '〿' && unicode.IsPunct(r) ||
		r == '…' || r == '〜'
}

func asciiProse(r rune) bool {
	return r > ' ' && r < 0x7f && r != '|' && r != '\\' && r != '='
}

func delimiter(b byte) bool {
	return b == '*' || b == '_' || b == '~' || b == '<' || b == '>'
}

const keepNextLine = "<!-- ja-spacing: keep-next-line -->"

var bareAddress = regexp.MustCompile(`(?:[a-zA-Z][a-zA-Z0-9+.-]*://|mailto:|www\.)[^[:space:]<>]+|[A-Za-z0-9.!#$%&'*+/=?^_{}|~-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)

func protectedBytes(source []byte) (mask, urlBoundary []bool) {
	mask = make([]bool, len(source))
	urlBoundary = make([]bool, len(source))
	for _, url := range bareAddress.FindAllIndex(source, -1) {
		if url[0] > 0 && source[url[0]-1] == '<' || url[0] >= 2 && bytes.Equal(source[url[0]-2:url[0]], []byte("](")) {
			continue
		}
		urlBoundary[url[0]] = true
		end := url[1]
		for end < len(source) && source[end] == ' ' {
			end++
		}
		protect(mask, url[0], end)
	}
	keep := false
	for start := 0; start < len(source); {
		line, _, found := bytes.Cut(source[start:], []byte("\n"))
		if keep {
			protect(mask, start, start+len(line))
		} else {
			protectQuotes(mask[start:start+len(line)], line)
		}
		keep = bytes.Equal(bytes.TrimSpace(line), []byte(keepNextLine))
		if !found {
			break
		}
		start += len(line) + 1
	}
	return mask, urlBoundary
}

func protect(mask []bool, start, end int) {
	for i := start; i < end; i++ {
		mask[i] = true
	}
}

func protectQuotes(mask []bool, line []byte) {
	type quote struct {
		start int
		close rune
	}
	var open []quote
	for i, r := range string(line) {
		if r == '"' && i > 0 && line[i-1] == '\\' {
			continue
		}
		if len(open) > 0 && r == open[len(open)-1].close {
			q := open[len(open)-1]
			protect(mask, q.start, i)
			open = open[:len(open)-1]
			continue
		}
		switch r {
		case '「':
			open = append(open, quote{i, '」'})
		case '『':
			open = append(open, quote{i, '』'})
		case '“':
			open = append(open, quote{i, '”'})
		case '"':
			open = append(open, quote{i, '"'})
		}
	}
}
