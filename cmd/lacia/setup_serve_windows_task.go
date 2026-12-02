package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"github.com/imos/lacia-system/internal/effect/program"
	"github.com/imos/lacia-system/internal/home"
)

const windowsTaskDescription = "Lacia: start the local server at sign-in"

type windowsServeTask struct {
	name string
	sid  string
}

func windowsTask(label string) (windowsServeTask, error) {
	owner, err := user.Current()
	if err != nil {
		return windowsServeTask{}, fmt.Errorf("Windowsタスクを登録する利用者を確認できませんでした: %w", err)
	}
	if !strings.HasPrefix(owner.Uid, "S-1-") {
		return windowsServeTask{}, errors.New("Windowsタスクを登録する利用者のSIDを確認できませんでした")
	}
	// The scheduler's root namespace is shared by all users on the machine.
	// Keep separately configured trial installations apart within one account.
	tools, err := filepath.Abs(home.Dir(os.Getenv))
	if err != nil {
		return windowsServeTask{}, err
	}
	id := sha256.Sum256([]byte(label + "\x00" + strings.ToLower(tools)))
	return windowsServeTask{name: fmt.Sprintf("Lacia-%s-%x", owner.Uid, id[:8]), sid: owner.Uid}, nil
}

func windowsServeTaskXML(sid, bin, tools, config, state, root string) (string, error) {
	// The scheduler may expand environment placeholders in the executable,
	// arguments and working directory. These must be literal paths.
	for _, path := range []string{bin, tools, config, state, root} {
		if strings.ContainsAny(path, "\"%\r\n\x00") {
			return "", fmt.Errorf("Windowsタスクのパスとして使えない文字が含まれています: %s", path)
		}
	}
	if tools == "" || config == "" || state == "" || strings.HasSuffix(config, "\\") || strings.HasSuffix(config, "/") {
		return "", errors.New("Windowsタスクに渡す設定ファイルの名前がありません")
	}
	escape := func(value string) string {
		var escaped strings.Builder
		xml.EscapeText(&escaped, []byte(value))
		return escaped.String()
	}
	return fmt.Sprintf(`<Task version="1.3" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Description>%s</Description></RegistrationInfo>
  <Triggers><LogonTrigger><Enabled>true</Enabled><UserId>%s</UserId></LogonTrigger></Triggers>
  <Principals><Principal id="owner"><UserId>%s</UserId><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal></Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <RestartOnFailure><Interval>PT1M</Interval><Count>3</Count></RestartOnFailure>
  </Settings>
  <Actions Context="owner"><Exec><Command>%s</Command><Arguments>%s</Arguments><WorkingDirectory>%s</WorkingDirectory></Exec></Actions>
</Task>`, escape(windowsTaskDescription), escape(sid), escape(sid), escape(bin), escape("serve --windows-task-home "+windowsTaskArgument(tools)+" --config "+windowsTaskArgument(config)+" --state "+windowsTaskArgument(state)), escape(root)), nil
}

// The paths have already been checked for quotation marks. Only backslashes
// immediately before the closing quotation mark need doubling.
func windowsTaskArgument(path string) string {
	return `"` + path + strings.Repeat(`\`, len(path)-len(strings.TrimRight(path, `\`))) + `"`
}

func (task windowsServeTask) call(ctx context.Context, action, input string) (string, error) {
	ps, err := program.PowerShell()
	if err != nil {
		return "", err
	}
	units := utf16.Encode([]rune(windowsTaskScript))
	code := make([]byte, 0, len(units)*2)
	for _, unit := range units {
		code = binary.LittleEndian.AppendUint16(code, unit)
	}
	cmd := ps.Command(ctx, "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(code))
	cmd.Env = append(os.Environ(), "LACIA_TASK_OPERATION="+action, "LACIA_TASK_NAME="+task.name,
		"LACIA_TASK_OWNER="+task.sid, "LACIA_TASK_DESCRIPTION="+windowsTaskDescription, "LACIA_TASK_INPUT="+input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("Windowsタスク「%s」の操作に失敗しました: %w\n%s", task.name, err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(strings.TrimPrefix(string(out), "\uFEFF")), nil
}

// Use COM's numeric task states and HRESULTs so behavior does not depend on
// the language of Windows or the user's PowerShell profile.
const windowsTaskScript = `
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
$service = New-Object -ComObject 'Schedule.Service'
$service.Connect()
$folder = $service.GetFolder('\')
$name = $env:LACIA_TASK_NAME
function Get-LaciaTask {
    try { return $folder.GetTask($name) }
    catch {
        $reason = $_.Exception.GetBaseException()
        if ($reason.HResult -ne -2147024894) { throw }
        return $null
    }
}
function Get-LaciaTaskState($registered) {
    if ($null -eq $registered) { return 'missing' }
    if ($registered.GetInstances(0).Count -gt 0) { return '4' }
    $state = [int]$registered.State
    if ($state -eq 0) { throw "レイシアのWindowsタスクがいま動いているか確認できません。" }
    return [string]$state
}
$task = Get-LaciaTask
if ($null -ne $task) {
    $definition = $task.Definition
    $owner = $definition.Principal.UserId
    if ($owner -notlike 'S-1-*') {
        $owner = ([Security.Principal.NTAccount]$owner).Translate([Security.Principal.SecurityIdentifier]).Value
    }
    if ($definition.RegistrationInfo.Description -cne $env:LACIA_TASK_DESCRIPTION -or $owner -cne $env:LACIA_TASK_OWNER) {
        throw "同じ名前のWindowsタスクは、このレイシアが登録したものと確認できません。"
    }
}
switch ($env:LACIA_TASK_OPERATION) {
    'state' {
        Get-LaciaTaskState $task
    }
    'register' {
        if ((Get-LaciaTaskState $task) -in @('2', '4')) { throw "レイシアのサーバーがまだ動いています。" }
        # Use create or update, never force create-or-update against an uninspected task.
        $flags = if ($null -eq $task) { 2 } else { 4 }
        $null = $folder.RegisterTask($name, $env:LACIA_TASK_INPUT, $flags, $env:LACIA_TASK_OWNER, $null, 3, $null)
    }
    'start' {
        if ($null -eq $task -or -not $task.Enabled) { throw "レイシアの自動起動の登録が有効になっていません。" }
        if ((Get-LaciaTaskState $task) -notin @('2', '4')) { $task.Run($null).InstanceGuid }
    }
    'stop-started' {
        if ($null -ne $task) {
            $instances = $task.GetInstances(0)
            for ($i = 1; $i -le $instances.Count; $i++) {
                $instance = $instances.Item($i)
                if ($instance.InstanceGuid -eq $env:LACIA_TASK_INPUT) {
                    $instance.Stop()
                    break
                }
            }
        }
    }
    'wait' {
        while ((Get-LaciaTaskState $task) -in @('2', '4')) {
            Start-Sleep -Milliseconds 400
            $task = Get-LaciaTask
        }
    }
    'remove' {
        if ($null -ne $task) {
            if ((Get-LaciaTaskState $task) -in @('2', '4')) { throw "レイシアのサーバーがまだ動いています。" }
            $folder.DeleteTask($name, 0)
        }
    }
    default { throw "指定されたWindowsタスクの操作が分かりません。" }
}
`
