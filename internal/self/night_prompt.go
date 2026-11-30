package self

import "strings"

func nightPrompt(template, addition string, replace *strings.Replacer) string {
	if addition == "" {
		return replace.Replace(template)
	}
	before, after, ok := strings.Cut(template, "\n## 材料\n")
	if !ok {
		before, after = "", template
	} else {
		after = "\n## 材料\n" + after
	}
	// The records can add instructions, but not introduce substitutions.
	return replace.Replace(before) + "\n## この記録で足すこと\n\n" + addition + "\n" + replace.Replace(after)
}
