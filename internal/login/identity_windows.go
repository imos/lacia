package login

import (
	"errors"
	"os"
)

func separateIdentitySupported() error {
	return errors.New("Windowsの試験版では、別のログインを分けて起動する設定を使えません")
}

func setProcessGroups([]int) error       { return separateIdentitySupported() }
func setProcessGID(int) error            { return separateIdentitySupported() }
func setProcessUID(int) error            { return separateIdentitySupported() }
func owner(os.FileInfo) (int, int, bool) { return 0, 0, false }
func readOnlyFS(string) bool             { return false }
