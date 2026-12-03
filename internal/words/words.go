// Package words finds the words of the list in the rules (words.md): words
// Lacia tends to write that a reader seldom hears. It only points at them;
// the writer decides.
package words

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/imos/lacia-system/internal/mdlink"
	"github.com/imos/lacia-system/internal/rules/docs"
)

const (
	name            = "words"
	replaceHeading  = "## 置き換える言葉"
	considerHeading = "## 前後を読んで決める言葉"
	// The marks writing.md has where the two lists are shown.
	replaceMark  = "{{置き換える言葉}}"
	considerMark = "{{前後を読んで決める言葉}}"
	// contextRunes is how much of the line is shown on each side of a word.
	contextRunes = 30
)

// Term is a row of the list.
type Term struct {
	Word string
	// Replace is true for a word to replace wherever it is found.
	Replace bool
	// First and second are the last two cells: how to say it in a sentence
	// and as a noun, or what to write instead and when it may stay.
	First, Second string
	// The first group, when the pattern has one, is the word itself.
	pattern *regexp.Regexp
}

// Hit is one place a word was found.
type Hit struct {
	Line    int
	Term    Term
	Context string
}

// Load reads the list as the repository has it. root may be empty.
func Load(root string) ([]Term, error) {
	text, err := docs.ReadAll(root, name)
	if err != nil {
		return nil, err
	}
	return parse(text)
}

// parse reads the rows of the tables under the two headings. A row of a word
// has its pattern in the second cell, as inline code.
func parse(text string) ([]Term, error) {
	var terms []Term
	heading := ""
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "## ") {
			heading = line
		}
		if (heading != replaceHeading && heading != considerHeading) || !strings.HasPrefix(line, "|") {
			continue
		}
		word, rest, ok := strings.Cut(strings.Trim(line, "|"), "|")
		rest = strings.TrimSpace(rest)
		if !ok || !strings.HasPrefix(rest, "`") {
			continue
		}
		// The pattern is inline code and can contain a pipe for alternation.
		patternCell := strings.TrimLeft(rest, "`")
		delimiter := rest[:len(rest)-len(patternCell)]
		expression, rest, closed := strings.Cut(patternCell, delimiter)
		tail := strings.Split(rest, "|")
		if !closed || len(tail) != 3 || strings.TrimSpace(tail[0]) != "" {
			return nil, fmt.Errorf("言葉の一覧の%d行目は、列が4つではありません", i+1)
		}
		pattern, err := regexp.Compile(expression)
		if err != nil {
			return nil, fmt.Errorf("言葉の一覧の%d行目の「探す形」を読めません: %w", i+1, err)
		}
		terms = append(terms, Term{Word: strings.TrimSpace(word), Replace: heading == replaceHeading, First: strings.TrimSpace(tail[1]), Second: strings.TrimSpace(tail[2]), pattern: pattern})
	}
	return terms, nil
}

// Of returns the words to replace, or those to consider.
func Of(terms []Term, replace bool) []Term {
	var out []Term
	for _, t := range terms {
		if t.Replace == replace {
			out = append(out, t)
		}
	}
	return out
}

// Fill writes the list where the rules show it.
func Fill(root, text string) (string, error) {
	if !strings.Contains(text, replaceMark) && !strings.Contains(text, considerMark) {
		return text, nil
	}
	terms, err := Load(root)
	if err != nil {
		return "", err
	}
	table := "| 言葉 | 文で言うとき | 名詞が要るとき |\n| --- | --- | --- |"
	for _, t := range Of(terms, true) {
		table += "\n" + strings.ReplaceAll("| "+t.Word+" | "+t.First+" | "+t.Second+" |", "|  |", "| |")
	}
	var names []string
	for _, t := range Of(terms, false) {
		names = append(names, "「"+t.Word+"」")
	}
	return strings.NewReplacer(replaceMark, table, considerMark, strings.Join(names, "")).Replace(text), nil
}

var (
	skipped = []*regexp.Regexp{
		regexp.MustCompile("`[^`\n]*`"),
		regexp.MustCompile(`\]\([^)\n]*\)`),
		regexp.MustCompile(`https?://[^\s）)]+`),
		regexp.MustCompile(`「[^」\n]*」`),
		regexp.MustCompile(`『[^』\n]*』`),
		regexp.MustCompile(`(?m)^[ \t]*>.*$`),
	}
	// Letters stand for what is skipped, so that a word next to it does not
	// look like one that stands alone.
	mask = func(s []byte) []byte {
		out := []byte(strings.Repeat("x", len(s)))
		for i, b := range s {
			if b == '\n' {
				out[i] = b
			}
		}
		return out
	}
)

// prose hides what is not the writer's own prose, keeping every offset.
func prose(source string) string {
	lines := strings.SplitAfter(source, "\n")
	fenced := false
	for i, line := range lines {
		fence := mdlink.Fence(line)
		if fence || fenced {
			lines[i] = string(mask([]byte(line)))
		}
		if fence {
			fenced = !fenced
		}
	}
	text := []byte(strings.Join(lines, ""))
	for _, re := range skipped {
		text = re.ReplaceAllFunc(text, mask)
	}
	return string(text)
}

// Find lists where the words are, line by line.
func Find(terms []Term, source string) []Hit {
	source = strings.ReplaceAll(source, "\r\n", "\n")
	lines := strings.Split(source, "\n")
	var hits []Hit
	for i, text := range strings.Split(prose(source), "\n") {
		// A pattern may look at the characters around the word.
		text = "\n" + text + "\n"
		for _, t := range terms {
			for _, m := range t.pattern.FindAllStringSubmatchIndex(text, -1) {
				if len(m) > 2 {
					m = m[2:]
				}
				hits = append(hits, Hit{Line: i + 1, Term: t, Context: around(lines[i], m[0]-1, m[1]-1)})
			}
		}
	}
	return hits
}

// around cuts the line to what surrounds the bytes from start to end.
func around(line string, start, end int) string {
	from, to := start, end
	for n := 0; n < contextRunes && from > 0; n++ {
		_, size := utf8.DecodeLastRuneInString(line[:from])
		from -= size
	}
	for n := 0; n < contextRunes && to < len(line); n++ {
		_, size := utf8.DecodeRuneInString(line[to:])
		to += size
	}
	out := strings.TrimSpace(line[from:to])
	if from > 0 {
		out = "…" + out
	}
	if to < len(line) {
		out += "…"
	}
	return out
}

// Advice says what to do about the word.
func (t Term) Advice() string {
	var parts []string
	add := func(label, text string) {
		if text != "" {
			parts = append(parts, label+"："+text)
		}
	}
	if t.Replace {
		add("文で言うとき", t.First)
		add("名詞が要るとき", t.Second)
		return "置き換えます。" + strings.Join(parts, "。")
	}
	add("候補", t.First)
	add("残してよい場合", t.Second)
	return strings.Join(parts, "。")
}

func (h Hit) String() string {
	return fmt.Sprintf("%d行目 %s（%s）\n  %s", h.Line, h.Term.Word, h.Term.Advice(), h.Context)
}
