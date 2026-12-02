# Run from a clean checkout at the commit approved for the trial.
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [ValidatePattern('\A[0-9a-fA-F]{40}\z')]
    [string] $Commit,
    [switch] $BuildOnly,
    [switch] $Update,
    [string] $OutputPath,
    [string[]] $SetupArguments = @()
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

if ($env:OS -ne 'Windows_NT') {
    throw 'このスクリプトは、WindowsのPowerShellで実行してください。'
}
if ([bool] $BuildOnly -ne [bool] $OutputPath) {
    throw 'ビルドだけを試すときは、-BuildOnlyと-OutputPathを両方指定してください。'
}

$git = Get-Command git.exe -CommandType Application -ErrorAction SilentlyContinue
if (!$git) {
    throw 'Gitが見つかりません。会社の案内か https://git-scm.com/install/windows に従って入れ、新しいPowerShellから実行してください。'
}
$gitPath = @($git)[0].Source

$source = $PSScriptRoot
$head = & $gitPath -C $source rev-parse --verify HEAD
if ($LASTEXITCODE -ne 0 -or $head -ne $Commit) {
    throw "ソースのHEADが指定されたコミット $Commit と一致しません。試験用のコミットを取り出してから実行してください。"
}
$changes = & $gitPath -C $source status --porcelain --untracked-files=all --ignored=matching
if ($LASTEXITCODE -ne 0 -or $changes) {
    throw 'ソースにローカルのファイルがあります。試験用に用意した変更のないチェックアウトで実行してください。'
}

$gomod = Get-Content -Raw -LiteralPath (Join-Path $source 'go.mod')
$toolchain = [regex]::Match($gomod, '(?m)^toolchain\s+(go[0-9]+\.[0-9]+\.[0-9]+)\s*$')
if (!$toolchain.Success) {
    throw 'go.modから、試験版をビルドするGoのバージョンを読めませんでした。'
}
$targetGo = $toolchain.Groups[1].Value
$go = Get-Command go.exe -CommandType Application -ErrorAction SilentlyContinue
if (!$go) {
    throw "Goが見つかりません。会社が許可する方法で $targetGo を入れてください。公式版とSHA-256は https://go.dev/dl/ で確かめられます。"
}
$goPath = @($go)[0].Source
$architecture = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()
switch ($architecture) {
    'X64'   { $targetArch = 'amd64' }
    'Arm64' { $targetArch = 'arm64' }
    default { throw "この試験版はWindowsのx64とArm64に対応しています。端末のCPUは $architecture です。" }
}

$buildEnv = @{
    GOTOOLCHAIN = 'local'
    GOENV = 'off'
    GOWORK = 'off'
    GOFLAGS = ''
    GOOS = 'windows'
    GOARCH = $targetArch
    CGO_ENABLED = '0'
}
$oldEnv = @{}
$buildDirectory = $null
try {
    try {
        foreach ($name in $buildEnv.Keys) {
            $oldEnv[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
            [Environment]::SetEnvironmentVariable($name, $buildEnv[$name], 'Process')
        }

        $goVersion = & $goPath version
        if ($LASTEXITCODE -ne 0 -or $goVersion -notmatch ('^go version ' + [regex]::Escape($targetGo) + ' windows/')) {
            throw "このソースのビルドには $targetGo が必要です。利用できるGoは「$goVersion」です。会社が許可する方法か https://go.dev/dl/ から対応するGoを入れてください。"
        }

        $buildDirectory = Join-Path ([System.IO.Path]::GetTempPath()) ('lacia-build-' + [guid]::NewGuid().ToString('N'))
        New-Item -Path $buildDirectory -ItemType Directory | Out-Null
        $binary = Join-Path $buildDirectory 'lacia.exe'
        & $goPath -C $source build -mod=readonly -trimpath -buildvcs=true -o $binary ./cmd/lacia
        if ($LASTEXITCODE -ne 0) {
            throw "レイシアをビルドできませんでした。対象は $Commit です。"
        }

        $metadata = & $goPath version -m $binary
        if ($LASTEXITCODE -ne 0 -or !($metadata -match "\bvcs\.revision=$Commit$") -or !($metadata -match '\bvcs\.modified=false$')) {
            throw "ビルドした試験版のソースが、指定されたコミット $Commit と一致しません。"
        }
    } finally {
        foreach ($name in $oldEnv.Keys) {
            [Environment]::SetEnvironmentVariable($name, $oldEnv[$name], 'Process')
        }
    }

    & $binary version
    if ($LASTEXITCODE -ne 0) {
        throw 'ビルドした試験版を起動できませんでした。'
    }

    if ($BuildOnly) {
        $destination = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutputPath)
        Copy-Item -LiteralPath $binary -Destination $destination
        return
    }

    if ($Update) { $SetupArguments += "--windows-update" }
    & $binary setup @SetupArguments --windows-source $source
    if ($LASTEXITCODE -ne 0) {
        throw 'レイシアの初期設定を終えられませんでした。上に出た理由をご確認ください。'
    }
} finally {
    if ($buildDirectory) {
        Remove-Item -LiteralPath $buildDirectory -Recurse -Force -ErrorAction SilentlyContinue
    }
}
