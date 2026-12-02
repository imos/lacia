package localstorage

import (
	"errors"
	"time"
)

func Scan(string, time.Time) (Report, error) {
	return Report{}, errors.New("Windowsの試験版では、作業ファイルのディスク使用量を計測できません")
}
