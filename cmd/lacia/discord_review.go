package main

import (
	"regexp"
	"strings"

	"github.com/imos/lacia-system/internal/discord"
)

var discordOpeningMention = regexp.MustCompile(`^<@!?[0-9]+>`)

// The monitor must not hand a request addressed to a human to the bot.
func discordRequestAddressesAnother(text string, members []discord.Member) bool {
	opening, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if discordOpeningMention.MatchString(opening) {
		return true
	}
	names := []string{"お父さん", "お母さん", "パパ", "ママ"}
	for _, member := range members {
		if member.Name != "" {
			names = append(names, member.Name)
			if !strings.HasSuffix(member.Name, "さん") {
				names = append(names, member.Name+"さん")
			}
		}
	}
	for _, name := range names {
		after, hasName := strings.CutPrefix(opening, name)
		if hasName && (after == "へ" || strings.HasPrefix(after, "へ、") ||
			strings.HasPrefix(after, "、") || strings.HasPrefix(after, "，") ||
			strings.HasPrefix(after, ",") || strings.HasPrefix(after, "：") ||
			strings.HasPrefix(after, ":") || strings.HasPrefix(after, " ") ||
			strings.HasPrefix(after, "　") || after == "") {
			return true
		}
	}
	return false
}
