package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/imos/lacia-system/internal/rules"
	"github.com/imos/lacia-system/internal/task"
)

// rulesFor finds the repository the rules are read for and the name its
// owner is called by. Without a repository the embedded rules still print.
func rulesFor() (root, owner string) {
	root, _ = findRoot("")
	var cfg task.Config
	if root != "" {
		cfg, _ = task.LoadConfig(root)
	}
	return root, cfg.OwnerName()
}

// runRules prints the rules a conversation follows: without a name, all
// that the window conversation reads. They travel inside the binary; the
// repository may replace or extend them under rules/.
func runRules(args []string) error {
	root, owner := rulesFor()
	if len(args) > 1 {
		return usageError("rules")
	}
	if len(args) == 1 && args[0] == "--session-json" {
		current, err := rules.ReadSessionRules(root, owner)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(current)
	}
	if len(args) == 0 {
		text, err := rules.All(root, owner)
		if err != nil {
			return err
		}
		fmt.Print(text)
		return nil
	}
	if args[0] == "list" {
		printRulesList(root, owner)
		return nil
	}
	text, err := rules.Load(root, args[0], owner)
	if args[0] == "browser" {
		// The browser of this environment comes from its settings, so
		// that the rules need not name the environment.
		if settings, settingsErr := loadServeConfig(nil); settingsErr == nil {
			if note := nearbyBrowserNote(settings, owner); note != "" {
				if err != nil {
					text, err = "", nil
				}
				text = strings.TrimRight(text, "\n")
				if text != "" {
					text += "\n\n"
				}
				text += note
			}
		}
	}
	if err != nil {
		return err
	}
	fmt.Print(text)
	return nil
}

func printRulesList(root, owner string) {
	for _, doc := range rules.List(root, owner) {
		mark := ""
		if doc.Own {
			mark = "（このリポジトリーのrules/の文書）"
		}
		fmt.Printf("%-12s %s%s\n", doc.Name, doc.Title, mark)
		if doc.When != "" {
			fmt.Println("             " + doc.When)
		}
	}
	fmt.Println("\nlacia rules <名前> で読めます。lacia rules core は、coreに続けてwritingを出します。サブエージェントはこれを読みます。")
	fmt.Println("名前を省くと、窓口の会話が読む、core、writing、window、voiceを続けて出します。")
}
