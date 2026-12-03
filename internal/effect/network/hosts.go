package network

// hosts are the hosts on the internet lacia may reach, and what for. A name
// that starts with a dot stands for the hosts under it. GitHub is reached
// by git and curl, which internal/effect/program starts, except for the
// list of releases.
var hosts = []string{
	"github.com",                           // the latest release of lacia, which redirects to its files
	"release-assets.githubusercontent.com", // the files of a release
	"discord.com",                          // Discord's API: messages, reactions, threads and files
	".discord.gg",                          // Discord's gateway, which tells of new messages
	"cdn.discordapp.com",                   // images people attach on Discord
	"oauth2.googleapis.com",                // Google's tokens, for the calendar
	"www.googleapis.com",                   // Google Calendar
}

// Only ALBPublicKey uses this regional HTTPS origin. It validates the region
// and key ID before building the address, and never follows redirects.
const albPublicKeyPrefix = "https://public-keys.auth.elb."
