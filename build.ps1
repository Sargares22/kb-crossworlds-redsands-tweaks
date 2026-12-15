param(
    [string]$MinGWBin = ""
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $MyInvocation.MyCommand.Path
Set-Location $root

function Find-Tool($name) {
    if ($MinGWBin -and (Test-Path (Join-Path $MinGWBin $name))) {
        return (Join-Path $MinGWBin $name)
    }
    $local = "D:\KBTweaks\toolchain\llvm-mingw-20261202-ucrt-x86_64\bin\$name"
    if (Test-Path $local) { return $local }
    $cmd = Get-Command $name -ErrorAction SilentlyContinue
    if ($cmd) { return $cmd.Source }
    throw "Required tool not found: $name"
}

$gcc32   = Find-Tool "i686-w64-mingw32-gcc.exe"
$windres = Find-Tool "x86_64-w64-mingw32-windres.exe"

New-Item -ItemType Directory -Force "$root\cmd\kbtweak\assets" | Out-Null
New-Item -ItemType Directory -Force "$root\dist" | Out-Null

Write-Host "[1/4] Building 32-bit pass-through d3d9.dll..."
& $gcc32 -O2 -Wall -Wextra -shared `
    -o "$root\cmd\kbtweak\assets\d3d9.dll" `
    "$root\proxy\d3d9_proxy.c" "$root\proxy\d3d9_proxy.def" `
    -luser32 -lshell32 -lgdi32 -lole32 -static-libgcc
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

Write-Host "[2/4] Building kbshops.exe..."
go build -ldflags "-s -w" -o "$root\cmd\kbtweak\assets\kbshops.exe" ./cmd/kbshops
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

Write-Host "[3/4] Compiling Windows manifest/version resource..."
& $windres -I "$root\cmd\kbtweak\rsrc" -O coff `
    -i "$root\cmd\kbtweak\rsrc\kbtweak.rc" `
    -o "$root\cmd\kbtweak\rsrc_windows_amd64.syso"
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

Write-Host "[4/4] Building kbtweak.exe (GUI + CLI)..."
go build -ldflags "-s -w -H=windowsgui" -o "$root\dist\kbtweak.exe" ./cmd/kbtweak
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

Copy-Item -Force "$root\cmd\kbtweak\assets\d3d9.dll" "$root\dist\d3d9.dll"
Copy-Item -Force "$root\cmd\kbtweak\assets\kbshops.exe" "$root\dist\kbshops.exe"

Write-Host "Done! Artifacts in $root\dist:"
Get-ChildItem "$root\dist" | Select-Object Name, Length | Format-Table -AutoSize
