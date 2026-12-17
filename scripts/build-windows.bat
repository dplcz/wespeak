@echo off
chcp 65001 >nul
setlocal

:: ==========================================
:: 1. 定义绝对路径 (避免相对路径混乱)
:: ==========================================
set SCRIPT_DIR=%~dp0
pushd "%SCRIPT_DIR%.."
set PROJECT_ROOT=%cd%
popd

set GOOS=windows
set GOARCH=amd64
set CGO_ENABLED=0

set CLIENT_DIR=%PROJECT_ROOT%\cmd\ts3gui
set DIST_DIR=%PROJECT_ROOT%\dist
set ICON=%PROJECT_ROOT%\assets\wespeak.ico
set MANIFEST=%PROJECT_ROOT%\scripts\app.manifest
set SYSO_TARGET=%CLIENT_DIR%\resource.syso
set EXE_OUTPUT=%DIST_DIR%\WeSpeak.exe

:: ==========================================
:: 2. 导出多分辨率 ICO 图标并生成 resource.syso
:: ==========================================
echo [1/4] 正在导出高清图标并生成资源文件...
pushd "%PROJECT_ROOT%"
go run ./cmd/ts3gui/winres/gen_icon.go "%ICON%"
if %ERRORLEVEL% neq 0 (
    popd
    echo [错误] 图标导出失败！
    goto :ERROR
)
popd

echo    - Manifest: %MANIFEST%
echo    - Icon:     %ICON%
echo    - Target:   %SYSO_TARGET%

where rsrc >nul 2>nul
if %ERRORLEVEL% neq 0 go install github.com/akavel/rsrc@latest

:: 清理目录下所有旧的 .syso（包括此前 go-winres 生成的 rsrc_*.syso），避免 too many .rsrc sections
if exist "%CLIENT_DIR%\*.syso" del /q "%CLIENT_DIR%\*.syso"

rsrc -arch amd64 -manifest "%MANIFEST%" -ico "%ICON%" -o "%SYSO_TARGET%"
if %ERRORLEVEL% neq 0 (
    echo [错误] 资源生成失败！
    goto :ERROR
)

:: ==========================================
:: 3. 编译无控制台 GUI 可执行文件
:: ==========================================
echo [2/4] 清理旧产物...
if not exist "%DIST_DIR%" mkdir "%DIST_DIR%"
if exist "%EXE_OUTPUT%" del /q "%EXE_OUTPUT%"

echo [3/4] 编译 WeSpeak.exe...
pushd "%CLIENT_DIR%"
echo 当前工作目录: %cd%
go build -trimpath -ldflags "-s -w -H=windowsgui" -o "%EXE_OUTPUT%" .
if %ERRORLEVEL% neq 0 (
    popd
    echo [错误] 编译失败！
    goto :ERROR
)
popd

echo [4/4] 编译成功: %EXE_OUTPUT%

:CLEANUP
if exist "%SYSO_TARGET%" del /q "%SYSO_TARGET%"
echo.
echo 按任意键退出...
pause > nul
exit /b 0

:ERROR
echo.
echo [严重错误] 脚本执行中断。
goto :CLEANUP
