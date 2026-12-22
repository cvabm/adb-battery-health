@echo off
setlocal
set "PATH=E:\msys64\mingw64\bin;%PATH%"
set CGO_ENABLED=1
go build -ldflags="-H windowsgui" -o adb-battery-health.exe .
if errorlevel 1 exit /b 1
echo Built adb-battery-health.exe
