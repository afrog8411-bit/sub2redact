# Build a self-contained Windows x64 server from an existing clean checkout.
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)][string]$OutputFile,
    [string]$Version = '0.2.29-sub2redact-local',
    [string]$Checkout = (Join-Path $PSScriptRoot '../..')
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

function Invoke-CheckedNativeProgram {
    param([string]$Program, [string[]]$Arguments)
    & $Program @Arguments
    if ($LASTEXITCODE -ne 0) {
        throw "Build command failed ($Program, exit $LASTEXITCODE)"
    }
}

$root = (Resolve-Path -LiteralPath $Checkout).Path
$target = [System.IO.Path]::GetFullPath($OutputFile, (Get-Location).Path)
if ($Version -notmatch '^[A-Za-z0-9][A-Za-z0-9._+-]{0,90}$' -or
    [System.IO.Path]::GetExtension($target) -ne '.exe' -or (Test-Path -LiteralPath $target)) {
    throw 'Choose a new .exe output file and a release version without whitespace.'
}
$gitRoot = Invoke-CheckedNativeProgram 'git.exe' @('-C', $root, 'rev-parse', '--show-toplevel')
if ((Resolve-Path -LiteralPath $gitRoot).Path -ne $root) {
    throw 'Use the root of a Sub2Redact Git checkout.'
}
$sha = Invoke-CheckedNativeProgram 'git.exe' @('-C', $root, 'rev-parse', 'HEAD')
$date = Invoke-CheckedNativeProgram 'git.exe' @('-C', $root, 'show', '--no-patch', '--format=%cI', 'HEAD')
if ($sha -cnotmatch '^[a-f0-9]{40}$' -or (Invoke-CheckedNativeProgram 'git.exe' @('-C', $root, 'status', '--porcelain'))) {
    throw 'A published build must use a clean source revision.'
}
$frontend = Join-Path $root 'frontend'
$bin = Join-Path $frontend 'node_modules/.bin'
$oldLifecycle = $env:npm_lifecycle_event
$oldCgo = $env:CGO_ENABLED
Push-Location -LiteralPath $frontend
try {
    Invoke-CheckedNativeProgram (Join-Path $bin 'vitest.cmd') @('run', 'src/i18n/__tests__/localeKeyCompleteness.spec.ts')
    Invoke-CheckedNativeProgram (Join-Path $bin 'vue-tsc.cmd') @('-b')
    $env:npm_lifecycle_event = 'build'
    Invoke-CheckedNativeProgram (Join-Path $bin 'vite.cmd') @('build')
    Set-Location -LiteralPath (Join-Path $root 'backend')
    $env:CGO_ENABLED = '0'
    if ((Invoke-CheckedNativeProgram 'go.exe' @('env','GOOS')) -ne 'windows' -or
        (Invoke-CheckedNativeProgram 'go.exe' @('env','GOARCH')) -ne 'amd64') {
        throw 'This release helper expects Windows amd64.'
    }
    $link = "-s -w -X main.Version=$Version -X main.Commit=$sha -X main.Date=$date -X main.BuildType=release"
    Invoke-CheckedNativeProgram 'go.exe' @('build','-p=1','-mod=readonly','-buildvcs=true','-trimpath',
        '-tags=embed,timetzdata','-ldflags',$link,'-o',$target,'./cmd/server')
    $info = Invoke-CheckedNativeProgram 'go.exe' @('version','-m',$target)
    foreach ($required in @('vcs.modified=false',"vcs.revision=$sha",'-tags=embed,timetzdata','-trimpath=true')) {
        if (-not ($info -match [regex]::Escape($required))) {
            throw "Unverified build metadata ($required)"
        }
    }
    Get-FileHash -Algorithm SHA256 -LiteralPath $target
}
finally {
    $env:npm_lifecycle_event = $oldLifecycle
    $env:CGO_ENABLED = $oldCgo
    Pop-Location
}
