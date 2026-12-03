// Package builtin contains the files that ship inside lacia.
package builtin

import "embed"

//go:embed all:starter/files
var Starter embed.FS

//go:embed defaults/rules/*.md defaults/routines/*.md
var Defaults embed.FS

//go:embed defaults/night/tidy.md
var NightTidy string

//go:embed defaults/night/rewrite.md
var NightRewrite string

//go:embed defaults/night/shorten.md
var NightShorten string

//go:embed defaults/night/fewer.md
var NightFewer string

//go:embed defaults/night/recount.md
var NightRecount string

//go:embed internal/chat/behavior.md
var ChatBehavior string

//go:embed internal/codex/instructions.md
var CodexInstructions string
