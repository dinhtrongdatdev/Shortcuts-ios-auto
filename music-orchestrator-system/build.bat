@echo off
rem Build the backend as a static Linux amd64 binary for Ubuntu (same as `make build-linux`).
rem Output: dist\music-orchestrator-server  (copy to /opt/music-orchestrator/ on the server)
setlocal

cd /d "%~dp0music-orchestrator-be" || exit /b 1

where go >nul 2>nul
if errorlevel 1 (
    echo [build] Go not found in PATH. Install Go 1.22+ from https://go.dev/dl/
    exit /b 1
)

if not exist "..\dist" mkdir "..\dist"

set CGO_ENABLED=0
set GOOS=linux
set GOARCH=amd64

echo [build] go build linux/amd64 ...
go build -trimpath -ldflags="-s -w" -o "..\dist\music-orchestrator-server" .\cmd\server
if errorlevel 1 (
    echo [build] FAILED
    exit /b 1
)

echo [build] OK: %~dp0dist\music-orchestrator-server
endlocal
