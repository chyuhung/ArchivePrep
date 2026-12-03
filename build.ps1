$ErrorActionPreference = 'Stop'

# 关闭正在运行的实例，否则 exe 被占用会导致 go build 失败、留下旧程序。
Get-Process ArchivePrep -ErrorAction SilentlyContinue | Stop-Process -Force
Start-Sleep -Milliseconds 300

go vet ./...
if ($LASTEXITCODE -ne 0) { throw "go vet failed" }

go build -ldflags "-H windowsgui -s -w" -o ArchivePrep.exe .
if ($LASTEXITCODE -ne 0 -or -not (Test-Path ArchivePrep.exe)) { throw "go build failed" }

$info = Get-Item ArchivePrep.exe
Write-Host ("Built ArchivePrep.exe (GUI subsystem) at " + $info.LastWriteTime + ", size " + $info.Length)
