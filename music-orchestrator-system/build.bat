@echo off
rem Build the backend as a static Linux amd64 binary for Ubuntu (same as `make build-linux`).
rem Output: dist\server  (copy to /opt/music-orchestrator/ on the server)
setlocal

rem Opened by double-click: keep the window open at the end so the result can be read.
set "PAUSE_AT_END="
echo %cmdcmdline% | find /i "%~0" >nul && set "PAUSE_AT_END=1"

cd /d "%~dp0music-orchestrator-be" || goto :fail

where go >nul 2>nul
if errorlevel 1 (
    echo [build] Go not found in PATH. Install Go 1.22+ from https://go.dev/dl/
    goto :fail
)

if not exist "..\dist" mkdir "..\dist"

set CGO_ENABLED=0
set GOOS=linux
set GOARCH=amd64

echo [build] go build linux/amd64 ...
go build -trimpath -ldflags="-s -w" -o "..\dist\server" .\cmd\server
if errorlevel 1 goto :fail

echo [build] OK: %~dp0dist\server
set "RC=0"
goto :end

:fail
echo [build] FAILED
set "RC=1"

:end
if defined PAUSE_AT_END pause
endlocal & exit /b %RC%
