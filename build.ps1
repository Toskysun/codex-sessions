$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
try {
    New-Item -ItemType Directory -Path dist -Force | Out-Null
    go build -ldflags '-H windowsgui' -o dist/codex-sessions.exe .
    if ($LASTEXITCODE -ne 0) { throw 'Go build failed' }
    $image = [IO.File]::ReadAllBytes((Join-Path $PSScriptRoot 'dist/codex-sessions.exe'))
    $peOffset = [BitConverter]::ToInt32($image, 60)
    if ([BitConverter]::ToUInt16($image, $peOffset + 92) -ne 2) {
        throw 'Build must use the Windows GUI subsystem to avoid a console window'
    }
    Write-Output 'Built dist/codex-sessions.exe (Windows GUI subsystem)'
} finally {
    Pop-Location
}
