package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"

	"github.com/imos/lacia-system/internal/routine"
)

func runRoutine(args []string) error {
	if len(args) != 4 || args[0] != "report" {
		return usageError("run")
	}
	if apiBase() == "" {
		return errors.New(apiAddressHelp)
	}
	var f *os.File
	if args[3] == "-" {
		f = os.Stdin
	} else {
		var err error
		f, err = os.Open(args[3])
		if err != nil {
			return err
		}
		defer f.Close()
	}
	var report routine.Result
	decoder := json.NewDecoder(io.LimitReader(f, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&report); err != nil || decoder.Decode(new(any)) != io.EOF {
		return errors.New("定期タスクの実行結果を読めませんでした。決められた項目を使い、1つのJSONオブジェクトで渡してください")
	}
	return apiCall(http.MethodPost, "/api/routines/"+url.PathEscape(args[1])+"/runs/"+url.PathEscape(args[2]), report, nil)
}
