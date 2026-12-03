package schedule

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/builtin"
	"github.com/imos/lacia-system/internal/task"
)

const (
	nightTidyHeading    = "夜の整理に足すこと"
	nightRewriteHeading = "書き直しに足すこと"
)

// NightOptions contains the serve settings that remain in effect for S0001.
type NightOptions struct {
	At           string
	OffReason    string
	Fields       []Field
	TidyTemplate *string
}

// NightDefinition reads the nightly routine without giving it to the
// ordinary dispatcher. The dedicated runner keeps control of the two prompts
// and of what the model can read, do and return.
func NightDefinition(root string, loc *time.Location, options NightOptions) Definition {
	tidy := builtin.NightTidy
	if options.TidyTemplate != nil {
		tidy = *options.TidyTemplate
	}
	d := Definition{
		Job:          Job{ID: task.NightRoutineID, Name: task.NightRoutineID, Title: builtin.NightTitle, Area: task.SystemArea, Side: true, location: loc, Daily: options.At, Enabled: true},
		root:         root,
		tidyTemplate: options.TidyTemplate,
		Base: "## 夜の整理\n\n" + strings.TrimSpace(tidy) + "\n\n## 長い項目のまとめ直し\n\n" + strings.TrimSpace(builtin.NightShorten) +
			"\n\n## 項目を1つにするか、省く\n\n" + strings.TrimSpace(builtin.NightFewer) + "\n\n## 「わたしのこと」の書き直し\n\n" + strings.TrimSpace(builtin.NightRewrite),
	}
	local := filepath.Join(task.RoutineBase(task.SystemArea), task.NightRoutineID, task.RoutineLocalFile)
	if info, err := os.Lstat(filepath.Join(root, local)); err == nil && !info.Mode().IsRegular() {
		d.Err = fmt.Sprintf("%sは通常のファイルではありません", local)
	} else if !errors.Is(err, os.ErrNotExist) {
		// Local is shown with slashes on every OS, as Definition shows it.
		d.Local, d.Path = filepath.ToSlash(local), local
		d.Err = errorText(d.readNightLocal(root, local))
	}
	if d.Daily != "" && d.Daily != "off" && !clockPattern.MatchString(d.Daily) && d.Err == "" {
		d.Err = "夜の処理の時刻はHH:MMで指定してください"
	}
	if d.Daily == "" || d.Daily == "off" {
		d.Enabled, d.Daily = false, ""
	}
	if options.OffReason != "" || d.Err != "" {
		d.Enabled = false
	}
	if !hasSetting(d.Fields, "daily") {
		d.Fields = append(d.Fields, Field{Key: "self-at", Value: options.At, From: "設定"})
	}
	d.Fields = append(d.Fields, options.Fields...)
	d.Note = "相手のプロファイルがある場合は、伝言を受ける側を先に動かします。"
	if options.TidyTemplate != nil {
		d.Note = "夜の整理の本文は、設定のself-tidy-promptから読んでいます。\n" + d.Note
	}
	if !d.Enabled && d.Err == "" && options.OffReason == "" {
		d.Note = "夜の処理は止めてあります。\n" + d.Note
	}
	if options.OffReason != "" {
		d.Note = options.OffReason + "\n" + d.Note
	}
	d.Prompt = d.Base
	if d.Added != "" {
		d.Prompt += "\n\n## この記録で足すこと\n\n" + d.Added
	}
	return d
}

func hasSetting(fields []Field, key string) bool {
	for _, field := range fields {
		if field.Key == key {
			return true
		}
	}
	return false
}

func (d *Definition) readNightLocal(root, local string) error {
	data, err := os.ReadFile(filepath.Join(root, local))
	if err != nil {
		return err
	}
	d.nightLocalText = string(data)
	doc, err := task.ParseDoc(d.nightLocalText)
	if err != nil {
		return fmt.Errorf("%s: %w", local, err)
	}
	if doc.Get("id") != task.NightRoutineID {
		return fmt.Errorf("%sのidは%sにしてください", local, task.NightRoutineID)
	}
	for _, field := range doc.Fields {
		switch field.Key {
		case "id":
			continue
		case "daily":
			if !clockPattern.MatchString(field.Value) {
				return fmt.Errorf("%sのdailyには1つの時刻をHH:MMで書いてください", local)
			}
			d.Daily = field.Value
		case "enabled":
			if field.Value != "true" && field.Value != "false" {
				return fmt.Errorf("%sのenabledはtrueかfalseにしてください", local)
			}
			d.Enabled = field.Value == "true"
		default:
			return fmt.Errorf("%sの%sは、夜の処理の上書きには使えません", local, field.Key)
		}
		d.Fields = append(d.Fields, Field{Key: field.Key, Value: field.Value})
	}
	d.Added = strings.TrimSpace(doc.Body)
	return nil
}

// NightAdditions selects the record's phase-specific instructions. Keep the
// original text outside the prompt's replacement pass.
func (d Definition) NightAdditions() (tidy, rewrite string) {
	return task.Section(d.Added, nightTidyHeading), task.Section(d.Added, nightRewriteHeading)
}

func (d Definition) NightTidyTemplate() string {
	if d.tidyTemplate == nil {
		return ""
	}
	return *d.tidyTemplate
}

// NightLocalText is the startup snapshot, including the fields as written.
func (d Definition) NightLocalText() string { return d.nightLocalText }
