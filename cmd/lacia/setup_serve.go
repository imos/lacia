package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/imos/lacia-system/internal/effect/disk"
	"github.com/imos/lacia-system/internal/home"
)

// serveLabel names the definition that starts the server at login. The
// template registered the same one, so a machine set up from it is taken
// over. LACIA_LABEL names another, for a trial beside a real one.
func serveLabel() string {
	if label := os.Getenv("LACIA_LABEL"); label != "" {
		return label
	}
	return "jp.imoz.lacia.serve"
}

// keepServing registers the server to start at login, or takes the
// registration away. A server already running is asked to restart once it
// is idle when the binary was replaced; one that is registered anew is
// waited for, so that the page opened next answers. An update, which only
// replaces the binary of a machine set up before, adds no registration: an
// owner who chose to start the server another way, or a machine that only
// uses the commands, would otherwise get one with every update.
func keepServing(ctx context.Context, c *serveConfig, bin string, autostart, replaced bool) error {
	service, label := osPlatform.Service, serveLabel()
	st, err := service.Status(ctx, label)
	if errors.Is(err, errors.ErrUnsupported) {
		fmt.Printf("%v 起動するコマンドは、%s serveです。\n", err, bin)
		return nil
	}
	if err != nil {
		return err
	}
	if st.Foreign {
		return fmt.Errorf("%sは、別のものが置いたファイルのようです。そのままにしました", st.Where)
	}
	if !autostart {
		return stopServing(ctx, label, c)
	}
	if replaced && !st.Enabled && !st.Running {
		fmt.Println("ログインのときにサーバーを起動する登録は、ありません。更新では登録を足さないので、そのままにしました。登録するときは、lacia setupを実行してください。")
		return nil
	}
	tools, err := disk.OpenTools(home.Dir(os.Getenv))
	if err != nil {
		return err
	}
	defer tools.Close()
	if err := tools.MkdirAll("logs"); err != nil {
		return err
	}
	def, err := serveDefinition(c, bin, label)
	if err != nil {
		return err
	}
	changed, err := service.Register(ctx, def)
	if err != nil {
		return err
	}
	addr := c.value("addr")
	if st.Running {
		if changed {
			fmt.Println("ログインのときにサーバーを起動する定義を、いまのPATHで書き直しました。新しい定義は、次にログインしたときから使います。")
		}
		// Where nothing starts the server again, it is left running.
		if replaced && service.RestartAfterExit(ctx, label) == nil {
			if err := apiClient("http://"+addr).call(http.MethodPost, "/api/restart", nil, nil); err != nil {
				return fmt.Errorf("動いているサーバーに、新しいバージョンで起動し直すよう頼めませんでした。処理が空いているときにlacia restart --when-idleを実行してください: %w", err)
			}
			fmt.Println("動いているサーバーに、処理が終わったら新しいバージョンで起動し直すよう頼みました。")
		}
		return nil
	}
	if err := service.Start(ctx, label, func() error { return waitServing(addr) }); err != nil {
		return err
	}
	fmt.Println("わたしのサーバーを起動しました。サーバーは、このパソコンの中で動く、わたしの本体のプログラムです。ホームの画面を出し、そこに書いていただいた依頼を受け取ります。この端末にログインするたびに、自動で起動します。")
	return nil
}

// stopServing stops the server and takes its registration away. c is the
// configuration of the server, or nil to read it when it is needed.
func stopServing(ctx context.Context, label string, c *serveConfig) error {
	service := osPlatform.Service
	st, err := service.Status(ctx, label)
	if errors.Is(err, errors.ErrUnsupported) || err == nil && !st.Defined {
		return nil
	}
	if err != nil {
		return err
	}
	if err := service.Stop(ctx, label, drainServer(c)); err != nil {
		return err
	}
	if err := service.Unregister(ctx, label); err != nil {
		return err
	}
	fmt.Println("ログインのときにサーバーを起動する登録を外し、サーバーを止めました。")
	return nil
}

// stopForUpdate stops a running server and keeps its registration, so that
// it can be started again after the binary was replaced or restored. It
// reports whether there was one.
func stopForUpdate(ctx context.Context, c *serveConfig) (bool, error) {
	service, label := osPlatform.Service, serveLabel()
	st, err := service.Status(ctx, label)
	if err != nil || !st.Running {
		return false, err
	}
	return true, service.Stop(ctx, label, drainServer(c))
}

// startServing starts the registered server and waits until it answers.
func startServing(ctx context.Context, c *serveConfig) error {
	return osPlatform.Service.Start(ctx, serveLabel(), func() error { return waitServing(c.value("addr")) })
}

// drainServer asks the running server to end once its work is done, where
// the OS cannot end it at once. The request is taken back after the wait,
// so that the next server does not read it.
func drainServer(c *serveConfig) func() (func() error, error) {
	return func() (func() error, error) {
		if c == nil {
			var err error
			if c, err = loadServeConfig(nil); err != nil {
				return nil, err
			}
		}
		state, err := disk.OpenTools(*c.str("state"))
		if err != nil {
			return nil, err
		}
		err = state.CreateNew(restartRequestFile, nil, 0o600)
		created := err == nil
		if err != nil && !errors.Is(err, os.ErrExist) {
			state.Close()
			return nil, err
		}
		return func() error {
			defer state.Close()
			if !created {
				return nil
			}
			if err := state.RemoveFile(restartRequestFile); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			return nil
		}, nil
	}
}

// waitServing waits until the server answers, or says where to look.
func waitServing(addr string) error {
	deadline := time.Now().Add(20 * time.Second)
	for {
		err := apiClient("http://"+addr).request(http.MethodGet, "/healthz", nil, nil, 2*time.Second)
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("サーバーが、20秒たっても応えませんでした。ログ（%s）を見てください: %w", serveLog(), err)
		}
		time.Sleep(500 * time.Millisecond)
	}
}
