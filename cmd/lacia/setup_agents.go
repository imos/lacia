package main

import (
	"fmt"
	"github.com/imos/lacia-system/internal/agentcli"
	"strings"

	"github.com/imos/lacia-system/internal/caller"
)

// agentsQuestion is asked when both agents are installed. Which company
// each sends to is told here, where the owner chooses it.
const agentsQuestion = `わたしが使うAIを選んでください。このパソコンには、Claude Code（AnthropicのAI）とCodex（OpenAIのAI）の両方が入っています。わたしは、選んだAIを使って考えたり、作業したりします。そのため、わたしとのやり取りと、記録のフォルダーの中身は、そのAIの会社へ送られます。
  1. 両方を使う（おすすめ）: ふだんの会話やタスクはCodexで、夜の処理（その日のやり取りの整理）はClaude Codeで動かします。送り先はOpenAIとAnthropicです。どの作業をどちらで動かすかは、わたしを更新するときに見直すことがあります。
  2. Claude Codeだけを使う: 送り先はAnthropicだけです。
  3. Codexだけを使う: 送り先はOpenAIだけです。
番号を入力してください。`

var agentsAnswers = map[string]string{"1": agentsRecommended, "2": caller.Claude, "3": caller.Codex,
	agentsRecommended: agentsRecommended, caller.Claude: caller.Claude, caller.Codex: caller.Codex}

// chooseAgents decides the agents setting of a new machine. Only with both
// agents installed is there a choice to ask. With one, that one is chosen
// alone: an owner who was asked nothing does not start sending to another
// company by installing its agent later. With none, it is "recommended",
// for the owner to install either or both.
func chooseAgents(a *asker, given string) (string, error) {
	if given != "" {
		return given, nil
	}
	claude, codex := installed(caller.Claude), installed(caller.Codex)
	switch {
	case claude && codex:
		for {
			answer, err := a.ask(agentsQuestion, "1", "--agents")
			if err != nil {
				return "", err
			}
			if agents, ok := agentsAnswers[strings.TrimSpace(answer)]; ok {
				return agents, nil
			}
			fmt.Fprintln(a.out, "1、2、3のどれかの番号で答えてください。")
		}
	case claude || codex:
		have := caller.Codex
		if claude {
			have = caller.Claude
		}
		fmt.Printf("このパソコンには%[1]s（%[2]sのAI）だけが入っているので、会話も夜の処理も%[1]sで動かします。送り先は%[2]sだけです。\n", agentcli.Kind(have).Info().Title, agentcli.Kind(have).Info().Maker)
		return have, nil
	}
	fmt.Println("CodexもClaude Codeも見つかりませんでした。わたしは、どちらかを通して動きます。どちらかを入れて、ターミナルで1度起動してログインを済ませたら、lacia restart --when-idleを実行してください。両方を入れると、ふだんの会話やタスクはCodexで、夜の処理はClaude Codeで動かします（おすすめの割り当て）。")
	return agentsRecommended, nil
}

// setupAgentsText tells, at the end of lacia setup, what the conversations
// and the night run on, and whether that follows the recommendation.
func setupAgentsText(c *serveConfig) string {
	talk := conversationKind(c)
	if talk == "" {
		return nightOff(c)
	}
	night := ""
	if nightOff(c) == "" {
		night, _, _ = nightAgentOf(c).find()
	}
	var b strings.Builder
	switch night {
	case talk:
		fmt.Fprintf(&b, "会話も夜の処理も、%sで動かします。", agentcli.Kind(talk).Info().Title)
	case "":
		fmt.Fprintf(&b, "ふだんの会話やタスクは、%sで動かします。", agentcli.Kind(talk).Info().Title)
	default:
		fmt.Fprintf(&b, "ふだんの会話やタスクは%sで、夜の処理は%sで動かします。", agentcli.Kind(talk).Info().Title, agentcli.Kind(night).Info().Title)
	}
	switch agents := *c.str("agents"); agents {
	case agentsRecommended:
		b.WriteString("おすすめの割り当てです。")
	case caller.Claude, caller.Codex:
		other := caller.Codex
		if agents == caller.Codex {
			other = caller.Claude
		}
		fmt.Fprintf(&b, "%sだけを使うように決めています。", agentcli.Kind(agents).Info().Title)
		if !installed(other) {
			fmt.Fprintf(&b, "あとで%sを入れても、変わりません。", agentcli.Kind(other).Info().Title)
		}
	}
	return b.String()
}

// setupNightText introduces the night to a new owner. How to stop it and
// what is sent are in the install guide and lacia config.
func setupNightText(c *serveConfig) string {
	if conversationKind(c) == "" {
		return "CodexかClaude Codeが入ってから、動きはじめます。"
	}
	if off := nightOff(c); off != "" {
		return off
	}
	if _, _, err := nightAgentOf(c).find(); err != nil {
		return nightSummary(c)
	}
	return fmt.Sprintf("毎日%sに、その日のやり取りを振り返って整理し、わたしが自分について書いている文書（「わたしのこと」）を書き直します。こうして少しずつ、お役に立てるように育っていきます。その時刻にパソコンが眠っていたり、電源が切れていたりしたときは、その日のうちに、次にパソコンを使いはじめたときに行います。", *c.str("self-at"))
}
