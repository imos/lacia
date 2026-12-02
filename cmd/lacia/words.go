package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/imos/lacia-system/internal/words"
)

// runWords shows where the words of the list (lacia rules words) are.
func runWords(args []string) error {
	if len(args) == 0 || args[0] != "check" {
		return usageError("words")
	}
	if len(args) == 1 {
		return errors.New("点検するファイルを指定してください")
	}
	root, _ := findRoot("")
	terms, err := words.Load(root)
	if err != nil {
		return err
	}
	for _, path := range args[1:] {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		printHits(path, words.Find(terms, string(data)))
	}
	return nil
}

func printHits(name string, hits []words.Hit) {
	if len(hits) == 0 {
		fmt.Printf("%s: 一覧の言葉は見つかりませんでした。\n", name)
		return
	}
	fmt.Printf("%s: 一覧の言葉が%d件あります。1件ずつ前後を読んで、言い換えるか残すかを決めてください。\n", name, len(hits))
	for _, hit := range hits {
		fmt.Println(hit)
	}
}

// adviseWords shows the writer the words in a text just saved. Saving has
// already succeeded, so nothing here fails the command.
func adviseWords(root, name, text string, all bool) {
	terms, err := words.Load(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "注意: "+err.Error())
		return
	}
	if !all {
		terms = words.Of(terms, false)
	}
	if hits := words.Find(terms, text); len(hits) > 0 {
		printHits(name, hits)
	}
}
