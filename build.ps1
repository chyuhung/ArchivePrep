$ErrorActionPreference = 'Stop'

Push-Location $PSScriptRoot
try {
    # 关闭正在运行的实例，否则 exe 被占用会导致 go build 失败、留下旧程序。
    Get-Process ArchivePrep -ErrorAction SilentlyContinue | Stop-Process -Force
    Start-Sleep -Milliseconds 300

    # 先删旧产物：构建失败时不会留下一个"看起来成功"的旧 exe。
    if (Test-Path ArchivePrep.exe) { Remove-Item ArchivePrep.exe -Force }

    go vet ./...
    if ($LASTEXITCODE -ne 0) { throw "go vet failed" }

    go build -ldflags "-H windowsgui -s -w" -o ArchivePrep.exe .
    if ($LASTEXITCODE -ne 0 -or -not (Test-Path ArchivePrep.exe)) { throw "go build failed" }

    # 校验 PE 子系统：2 = GUI，3 = Console。
    # 若是 3，双击运行会拖一个黑框，这里直接判定失败，别把错的 exe 当成果。
    $bytes = [System.IO.File]::ReadAllBytes((Resolve-Path ArchivePrep.exe).Path)
    $peOff = [BitConverter]::ToInt32($bytes, 0x3C)
    $subsystem = [BitConverter]::ToUInt16($bytes, $peOff + 24 + 68)
    if ($subsystem -ne 2) {
        throw ("PE subsystem = $subsystem，应为 2（GUI）。" +
            "否则运行时会弹出控制台黑框，请检查 go build 是否带了 -H windowsgui。")
    }

    $info = Get-Item ArchivePrep.exe
    Write-Host ("Built ArchivePrep.exe (GUI subsystem) at " + $info.LastWriteTime + ", size " + $info.Length)
}
finally {
    Pop-Location
}
