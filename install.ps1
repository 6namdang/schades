[CmdletBinding()]
param(
    [switch]$NoPath
)

$ErrorActionPreference = 'Stop'
$baseUrl = $env:SCHADES_RELEASE_URL
if (-not $baseUrl) { $baseUrl = 'https://github.com/6namdang/schades-releases/releases/latest/download' }

$osArch = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture
switch ($osArch) {
    'X64' { $arch = 'amd64' }
    'Arm64' { $arch = 'arm64' }
    default { throw "Unsupported architecture: $osArch" }
}

$asset = "schades-windows-$arch.exe"
$installDir = Join-Path $env:LOCALAPPDATA 'schades\bin'
$target = Join-Path $installDir 'schades.exe'
[void][System.IO.Directory]::CreateDirectory($installDir)
$staged = Join-Path $installDir ([System.IO.Path]::GetRandomFileName())

try {
    curl.exe -fsSL --output $staged -- "$($baseUrl.TrimEnd('/'))/$asset"
    if ($LASTEXITCODE -ne 0) { throw "Could not download $asset." }
    if ((Get-Item -LiteralPath $staged).Length -eq 0) { throw 'The downloaded binary is empty.' }

    if ([System.IO.File]::Exists($target)) {
        [System.IO.File]::Replace($staged, $target, [NullString]::Value)
    } else {
        [System.IO.File]::Move($staged, $target)
    }
} finally {
    [System.IO.File]::Delete($staged)
}

if (-not $NoPath) {
    $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
    if (($userPath -split ';') -notcontains $installDir) {
        $newUserPath = (@($installDir, $userPath) | Where-Object { $_ }) -join ';'
        [Environment]::SetEnvironmentVariable('Path', $newUserPath, 'User')
    }
    if (($env:Path -split ';') -notcontains $installDir) {
        $env:Path = "$installDir;$env:Path"
    }
}

Write-Output "Installed $target"
