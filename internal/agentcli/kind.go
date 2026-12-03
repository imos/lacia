// Package agentcli describes the command-line agents Lacia can start.
package agentcli

import "github.com/imos/lacia-system/internal/effect/program"

type Kind string

const (
	Claude = "claude"
	Codex  = "codex"
)

type Info struct {
	Title       string
	Maker       string
	TrustAdvice string
	Program     func(string) program.Program
	cli         CLI
}

var kinds = map[Kind]Info{
	Claude: {
		Title:       "Claude Code",
		Maker:       "Anthropic",
		TrustAdvice: "はじめにClaude Codeが、このフォルダーを信頼するかを英語で尋ねます。記録のフォルダーはご自分のものなので、下向きの矢印キー（↓）で「Yes, I trust this folder」に合わせてから、Enterを押してください。はじめは「No, exit」が選ばれていて、そのままEnterを押すと、会話が始まらずに終わります。",
		Program:     program.ClaudeCode,
		cli:         ClaudeCode{},
	},
	Codex: {
		Title:       "Codex",
		Maker:       "OpenAI",
		TrustAdvice: "はじめにCodexが、このフォルダーを信頼するか（Trust this folder?）を英語で尋ねます。記録のフォルダーはご自分のものなので、「Trust and continue」を選んでEnterを押してください。",
		Program:     program.Codex,
		cli:         OpenAICodex{},
	},
}

func (k Kind) Info() Info { return kinds[k] }

func (k Kind) Known() bool {
	_, ok := kinds[k]
	return ok
}

func (k Kind) CLI() CLI { return kinds[k].cli }
