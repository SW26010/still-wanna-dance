@echo off
setlocal
rem Optional argument: the SWD staging directory. Never copy build intermediates there.
set "dest=%~f1"
if not defined dest set "dest=%~dp0..\..\artifacts\steamvr-panel\SWD"
set "vs="
if not defined VSCMD_VER (
    for /f "tokens=*" %%i in ('"%ProgramFiles(x86)%\Microsoft Visual Studio\Installer\vswhere.exe" -latest -products * -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath') do set "vs=%%i"
)
if defined vs call "%vs%\VC\Auxiliary\Build\vcvars64.bat" >nul
if /i not "%VSCMD_ARG_TGT_ARCH%"=="x64" (
    echo Run from an x64 Visual Studio developer prompt. 1>&2
    exit /b 1
)
set "out=%~dp0..\..\artifacts\swd-vr-build\%VCToolsVersion%"
if defined SWD_PANEL_BUILD_DIR set "out=%SWD_PANEL_BUILD_DIR%"
cmake -S "%~dp0." -B "%out%" -G Ninja -DCMAKE_BUILD_TYPE=Release -DCMAKE_TRY_COMPILE_CONFIGURATION=Release || exit /b 1
cmake --build "%out%" --target SWD-VR || exit /b 1
dumpbin /nologo /dependents "%out%\SWD-VR.exe" >"%out%\imports.txt" || exit /b 1
findstr /i /l /c:"openvr_api.dll" /c:"WebView2Loader.dll" "%out%\imports.txt" && exit /b 1
cmake --install "%out%" --prefix "%dest%" || exit /b 1
