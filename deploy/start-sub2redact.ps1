# PowerShell 7, unpacked Windows server bundle. This is a local, foreground
# launcher, not a Windows service or a scheduled task.
[CmdletBinding()]
param(
    [string]$DataDir = (Join-Path $env:LOCALAPPDATA 'Sub2Redact-RC10-Data'),
    [ValidateRange(1024,65535)][int]$Port = 18080,
    [string]$ModelDir,
    [string]$WordsFile,
    [switch]$Rollback
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
if (-not $IsWindows) { throw 'Use PowerShell 7 on Windows.' }
$base = $PSScriptRoot
$program = Join-Path $base $(if ($Rollback) {'rollback/sub2redact.exe'} else {'sub2redact.exe'})
$receipt = Join-Path $base $(if ($Rollback) {'tools/privacy-proof/rc10-recovery.json'} else {'tools/privacy-proof/rc10-verified.json'})
$record = Get-Content -Raw -LiteralPath $receipt | ConvertFrom-Json
if ($record.environment -ne 'isolated_synthetic' -or $null -ne $record.soak -or
    (Get-FileHash -Algorithm SHA256 -LiteralPath $program).Hash -ne $record.executable_sha256) {
    throw 'The server executable and functional receipt do not match.'
}

$directory = [System.IO.Path]::GetFullPath($DataDir, (Get-Location).Path)
if (($directory + '\').StartsWith(($base + '\'),[System.StringComparison]::OrdinalIgnoreCase)) {
    throw 'Keep private server data outside the installation package.'
}
$lock = Join-Path $directory '.installed'
$config = Join-Path $directory 'config.yaml'
if ((Test-Path -LiteralPath $lock) -and -not (Test-Path -LiteralPath $config -PathType Leaf)) {
    throw 'Installation lock found without its configuration. Restore the private backup first.'
}
$first = -not (Test-Path -LiteralPath $config -PathType Leaf)
if ($first -and $Rollback) { throw 'Rollback requires the existing private data directory.' }
[System.IO.Directory]::CreateDirectory($directory) | Out-Null

$start = [System.Diagnostics.ProcessStartInfo]::new()
$start.FileName = $program
$start.WorkingDirectory = $base
$start.UseShellExecute = $false
$start.CreateNoWindow = $true
$start.WindowStyle = [System.Diagnostics.ProcessWindowStyle]::Hidden
# Never inherit another project's database, administrator, Redis or JWT settings.
$start.Environment.Clear()
foreach ($key in @('SYSTEMROOT','WINDIR','PATH','TEMP','TMP','USERPROFILE','LOCALAPPDATA','APPDATA',
                   'HTTP_PROXY','HTTPS_PROXY','NO_PROXY','PRICING_REMOTE_URL','PRICING_HASH_URL','UPDATE_PROXY_URL')) {
    $value = [System.Environment]::GetEnvironmentVariable($key)
    if ($value) { $start.Environment[$key] = $value }
}
$start.Environment['DATA_DIR'] = $directory
$start.Environment['CONFIG_FILE'] = $config
$start.Environment['SERVER_HOST'] = '127.0.0.1'
$start.Environment['SERVER_PORT'] = [string]$Port
$start.Environment['GOMAXPROCS'] = '3'
$start.Environment['GOMEMLIMIT'] = '1536MiB'
$start.Environment['GATEWAY_CHAT_PRIVACY_PILOT'] = 'true'
$start.Environment['GATEWAY_PRIVACY_RECEIPT_FILE'] = $receipt
if ($ModelDir) {
    $start.Environment['GATEWAY_PRIVACY_MODEL_DIR'] = (Resolve-Path -LiteralPath $ModelDir).Path
}
if ($WordsFile) {
    $start.Environment['GATEWAY_PRIVACY_WORDS_FILE'] = (Resolve-Path -LiteralPath $WordsFile).Path
}

function Stop-OwnServerProcess {
    param([System.Diagnostics.Process]$Child)
    if ($null -eq $Child) { return }
    if (-not $Child.HasExited) {
        $Child.Kill()
        if (-not $Child.WaitForExit(10000)) { throw 'Local child did not stop.' }
    }
    $Child.Dispose()
}

if ($first) {
    $wizard = [System.Diagnostics.Process]::Start($start)
    try {
        if ($wizard.WaitForExit(400)) { throw 'Setup stopped. Check the selected port and private directory.' }
        Write-Host "Open http://127.0.0.1:$Port/setup to install. Keep this terminal open."
        # The Windows setup handler writes the config, then the lock, after
        # migrations. Its automatic process restart is Linux-only.
        while (-not ((Test-Path -LiteralPath $config -PathType Leaf) -and
                      (Test-Path -LiteralPath $lock -PathType Leaf))) {
            if ($wizard.WaitForExit(350)) { throw 'Setup exited before it completed.' }
        }
        # Let the final HTTP response finish before retiring only our wizard.
        $null = $wizard.WaitForExit(1200)
    }
    finally { Stop-OwnServerProcess $wizard }
}

# Share the launching console so Ctrl+C also reaches Go's graceful shutdown
# handler. Only the setup helper above runs without a console.
$start.CreateNoWindow = $false
$server = [System.Diagnostics.Process]::Start($start)
try {
    Write-Host "Starting Sub2Redact on http://127.0.0.1:$Port/ . Ctrl+C stops this process."
    while (-not $server.WaitForExit(500)) {}
    if ($server.ExitCode -ne 0) { throw "Server exited with status $($server.ExitCode). Check the local configuration." }
}
finally {
    if (-not $server.HasExited) { $null = $server.WaitForExit(30000) }
    Stop-OwnServerProcess $server
}
