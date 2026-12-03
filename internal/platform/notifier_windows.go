package platform

import (
	"context"
	"fmt"
	"syscall"
)

// toaster shows notifications as toasts, through Windows PowerShell: the
// notification API of Windows is a WinRT one, which PowerShell 5.1 can call
// without a helper of its own.
type toaster struct{}

func (toaster) Show(ctx context.Context, n Notification) error {
	toast, err := toastXML(n)
	if err != nil {
		return err
	}
	cmd, err := powerShell(ctx, toastScript, "LACIA_TOAST="+toast, "LACIA_TOAST_APP="+toastApp)
	if err != nil {
		return err
	}
	// The agent runs without a console of its own; a new one would flash
	// on the screen with every notification.
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	if _, err := runPowerShell(cmd); err != nil {
		return fmt.Errorf("Windowsの通知を出せませんでした: %w", err)
	}
	return nil
}

const toastScript = `
$ErrorActionPreference = 'Stop'
$null = [Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime]
$null = [Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime]
$xml = [Windows.Data.Xml.Dom.XmlDocument]::new()
$xml.LoadXml($env:LACIA_TOAST)
$toast = [Windows.UI.Notifications.ToastNotification]::new($xml)
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($env:LACIA_TOAST_APP).Show($toast)
`
