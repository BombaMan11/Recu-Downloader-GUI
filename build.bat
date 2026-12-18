@echo off
rem Builds Recu.exe in this folder. Change v1.2.06 to your version number first.
rem Build cache and temp files go in "Downloader - Recu\.temp", -trimpath on every go command.
set "TMPDIR=%~dp0..\.temp"
if not exist "%TMPDIR%" mkdir "%TMPDIR%"
set "GOCACHE=%TMPDIR%\go-build"
set "GOTMPDIR=%TMPDIR%"
set "TEMP=%TMPDIR%"
set "TMP=%TMPDIR%"
set "GOFLAGS=-trimpath"
go build -trimpath -ldflags="-H=windowsgui -s -w -X main.tag=v1.2.06" -buildvcs=false -o Recu.exe
if errorlevel 1 (
  echo.
  echo Build failed. Read the message above.
) else (
  echo.
  echo Built Recu.exe
)
pause
