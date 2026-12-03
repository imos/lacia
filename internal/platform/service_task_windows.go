package platform

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"github.com/imos/lacia-system/internal/home"
)

// taskScheduler starts the server when the owner signs in to Windows. It
// does not start it again when it ends, and it cannot end a server at once
// without cutting its work short.
type taskScheduler struct{}

// The states the script reports: COM's numbers, so that they do not depend
// on the language of Windows.
const (
	taskMissing  = "missing"
	taskDisabled = "1"
	taskQueued   = "2"
	taskRunning  = "4"
)

func taskActive(state string) bool { return state == taskRunning || state == taskQueued }

type windowsTask struct {
	name string
	sid  string
}

func newWindowsTask(label string) (windowsTask, error) {
	owner, err := user.Current()
	if err != nil {
		return windowsTask{}, fmt.Errorf("Windowsタスクを登録する利用者を確認できませんでした: %w", err)
	}
	if !strings.HasPrefix(owner.Uid, "S-1-") {
		return windowsTask{}, errors.New("Windowsタスクを登録する利用者のSIDを確認できませんでした")
	}
	// The scheduler's root namespace is shared by all users on the machine.
	// Keep separately configured trial installations apart within one account.
	tools, err := filepath.Abs(home.Dir(os.Getenv))
	if err != nil {
		return windowsTask{}, err
	}
	id := sha256.Sum256([]byte(label + "\x00" + strings.ToLower(tools)))
	return windowsTask{name: fmt.Sprintf("Lacia-%s-%x", owner.Uid, id[:8]), sid: owner.Uid}, nil
}

// taskState reads the task; the script refuses a task of the same name that
// lacia did not register.
func taskState(ctx context.Context, label string) (windowsTask, string, error) {
	task, err := newWindowsTask(label)
	if err != nil {
		return task, "", err
	}
	state, err := task.call(ctx, "state", "")
	return task, state, err
}

func (taskScheduler) Status(ctx context.Context, label string) (ServiceStatus, error) {
	task, state, err := taskState(ctx, label)
	if err != nil {
		return ServiceStatus{}, err
	}
	defined := state != taskMissing
	return ServiceStatus{Defined: defined, Enabled: defined && state != taskDisabled, Running: taskActive(state), Where: task.name}, nil
}

// Register leaves the task of a running server as it is: the scheduler
// refuses to change it.
func (taskScheduler) Register(ctx context.Context, def ServiceDef) (bool, error) {
	task, state, err := taskState(ctx, def.Label)
	if err != nil || taskActive(state) {
		return false, err
	}
	definition, err := taskXML(task.sid, def)
	if err != nil {
		return false, err
	}
	if _, err := task.call(ctx, "register", definition); err != nil {
		return false, err
	}
	return true, nil
}

func (taskScheduler) Start(ctx context.Context, label string, ready func() error) error {
	task, err := newWindowsTask(label)
	if err != nil {
		return err
	}
	instance, err := task.call(ctx, "start", "")
	if err != nil {
		return err
	}
	err = ready()
	if err == nil || instance == "" {
		return err
	}
	// A failed update must be able to restore the previous executable.
	// Stop only the instance this attempt started.
	cleanup, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, stopErr := task.call(cleanup, "stop-started", instance); stopErr != nil {
		return errors.Join(err, stopErr)
	}
	_, waitErr := task.call(cleanup, "wait", "")
	return errors.Join(err, waitErr)
}

func (taskScheduler) Stop(ctx context.Context, label string, drain func() (func() error, error)) error {
	task, state, err := taskState(ctx, label)
	if err != nil || !taskActive(state) {
		return err
	}
	done, err := drain()
	if err != nil {
		return err
	}
	wait, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	_, err = task.call(wait, "wait", "")
	doneErr := done()
	if err != nil {
		return errors.Join(fmt.Errorf("処理が終わるまで待ちましたが、サーバーはまだ停止していません。処理が終わってからもう一度お試しください: %w", err), doneErr)
	}
	return doneErr
}

func (taskScheduler) Unregister(ctx context.Context, label string) error {
	task, err := newWindowsTask(label)
	if err != nil {
		return err
	}
	_, err = task.call(ctx, "remove", "")
	return err
}

func (taskScheduler) RestartAfterExit(context.Context, string) error {
	return &Unsupported{OS: "Windows", Feature: "処理が空いたときの再起動", Instead: "自動起動を登録している場合は、Windowsにサインインし直してください。"}
}

func (task windowsTask) call(ctx context.Context, action, input string) (string, error) {
	cmd, err := powerShell(ctx, taskScript, "LACIA_TASK_OPERATION="+action, "LACIA_TASK_NAME="+task.name,
		"LACIA_TASK_OWNER="+task.sid, "LACIA_TASK_DESCRIPTION="+taskDescription, "LACIA_TASK_INPUT="+input)
	if err != nil {
		return "", err
	}
	out, err := runPowerShell(cmd)
	if err != nil {
		return "", fmt.Errorf("Windowsタスク「%s」の操作に失敗しました: %w", task.name, err)
	}
	return out, nil
}

// Use COM's numeric task states and HRESULTs so behavior does not depend on
// the language of Windows or the user's PowerShell profile.
const taskScript = `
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
