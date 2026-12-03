package self

import (
	"fmt"

	"github.com/imos/lacia-system/internal/platform"
)

// guardSupported refuses the night on Codex on Windows, before Codex is
// started. The guard is tried with Unix commands (checkGuard), and the
// night's profile needs the directory of Codex's own executable, which a
// launcher such as codex.cmd hides: Windows starts the program in a new
// process, where Unix replaces the launcher with it.
func guardSupported() error {
	return fmt.Errorf("%w（%w）", errUnguarded, &platform.Unsupported{
		OS:      "Windows",
		Feature: "Codexのサンドボックスが記録の中の読ませない場所を守れるかを確かめる方法がまだないので、夜の処理のCodex",
		Instead: "夜の処理にClaude Codeを使うときは、サーバーの設定ファイルに「self-agent = claude」と書いてください。",
	})
}
