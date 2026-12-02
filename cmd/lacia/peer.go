package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/discord"
	"github.com/imos/lacia-system/internal/request"
	"github.com/imos/lacia-system/internal/self"
)

// peerLabel asks the server how the settings call the peer profile. A
// server that cannot say leaves the general word.
func peerLabel() string {
	var got struct{ Peer string }
	if err := apiCall("GET", "/api/peer", nil, &got); err != nil || got.Peer == "" {
		return self.DefaultPeerLabel
	}
	return got.Peer
}

// runPeer is how Lacia talks to the peer profile, such as the one that
// answers on Discord: `tell` passes a message on, and `status` shows the
// reply. The server marks what goes through here as written by her, not by
// the user.
func runPeer(args []string) error {
	if apiBase() == "" {
		return errors.New(apiAddressHelp)
	}
	if len(args) == 2 && args[0] == "status" {
		var got request.Request
		if err := apiCall("GET", "/api/peer/messages/"+args[1], nil, &got); err != nil {
			return err
		}
		return printTold(got, peerLabel())
	}
	if len(args) == 0 || args[0] != "tell" {
		return usageError("peer")
	}
	fs := commandFlags("peer tell")
	taskID := fs.String("task", "", "話の対象のタスクのID")
	toDiscord := fs.Bool("discord", false, "相手のレイシアの返事を、相手側のDiscordにも投稿します")
	channel := fs.String("channel", "", "相手側のDiscordのチャンネルのID。相手のレイシアが、投稿するかどうかを決めます")
	file := fs.String("file", "", "相手のレイシアへ渡すPDFのパス。--discordか--channelと一緒に指定します")
	id := fs.String("id", "", "伝言のID（送り直すときに同じものを指定します）")
	wait := fs.Bool("wait", false, "返事が届くまで待ちます")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *toDiscord && *channel != "" {
		return errors.New("--discordと--channelは、どちらか一方だけを指定してください")
	}
	body := map[string]any{"discord": *toDiscord, "channel": *channel}
	if *file != "" {
		if !*toDiscord && *channel == "" {
			return errors.New("--fileは、--discordか--channelと一緒に指定してください")
		}
		pdf, err := readPDF(*file)
		if err != nil {
			return err
		}
		body["file"] = pdf
	}
	timeout := 30 * time.Second
	if *channel != "" || *file != "" {
		// The chat side's server asks Discord about the channel, and a file
		// may take as long as one sent with `lacia task attach`.
		timeout = uploadTimeout
	}
	text := strings.Join(fs.Args(), " ")
	if text == "-" || text == "" {
		data, err := os.ReadFile("/dev/stdin")
		if err != nil {
			return err
		}
		text = string(data)
	}
	if *id == "" {
		*id = "m-" + request.NewToken()
	}
	body["id"], body["text"], body["task"] = *id, text, *taskID
	var got request.Request
	if err := apiClient(apiBase()).request("POST", "/api/peer/messages", body, &got, timeout); err != nil {
		return fmt.Errorf("%w\n届いたかどうか分からないときは、lacia peer status %sで確かめてください", err, *id)
	}
	peer := peerLabel()
	fmt.Fprintf(os.Stderr, "%sへ伝えました。伝言のIDは%sです。\n", peer, got.ID)
	if !*wait {
		return nil
	}
	for got.Status == request.Queued || got.Status == request.Running {
		time.Sleep(3 * time.Second)
		if err := apiCall("GET", "/api/peer/messages/"+got.ID, nil, &got); err != nil {
			return err
		}
	}
	return printTold(got, peer)
}

// readPDF reads the PDF that goes with a message. The chat side's server
// applies the same rule again before it keeps the file.
func readPDF(path string) (map[string]any, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > discord.MaxAttachmentBytes {
		return nil, errors.New("添えられるのは、8 MiB以下の通常のPDFファイルです")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	name := filepath.Base(path)
	return map[string]any{"name": name, "data": data}, discord.CheckPDF(name, data)
}

func printTold(r request.Request, peer string) error {
	switch r.Status {
	case request.Queued, request.Running:
		fmt.Printf("伝言%sは、%sで「%s」です。返事は、まだありません。\n", r.ID, peer, r.StatusLabel())
	case request.Done:
		fmt.Println(r.Reply)
	default:
		return fmt.Errorf("伝言%sは「%s」で終わりました。%s", r.ID, r.StatusLabel(), r.Error)
	}
	return nil
}
