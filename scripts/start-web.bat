@echo off
chcp 65001 >nul
setlocal
cd /d "%~dp0.."

if not exist "bin\xjweb.exe" (
  echo [*] 首次运行，正在编译...
  where go >nul 2>nul
  if errorlevel 1 (
    echo [!] 未找到 Go 工具链，无法编译。请先安装 Go 1.26+ 或使用已编译的 bin\xjweb.exe
    pause
    exit /b 1
  )
  go build -trimpath -o bin\xjweb.exe .\cmd\web
  if errorlevel 1 ( echo [!] 编译失败 & pause & exit /b 1 )
)

if "%XJ_ADMIN_PASSWORD%"=="" (
  echo [!] 未设置 XJ_ADMIN_PASSWORD。
  echo     首次启动会自动生成随机管理员密码并打印一次，请记录。
  echo     如需自定义：set XJ_ADMIN_PASSWORD=你的密码  后重新运行本脚本。
)

echo.
echo ============================================
echo   Web 发件平台启动中...
echo   地址: http://127.0.0.1:18080
echo   数据: %~dp0..\data
echo   停止: 关闭本窗口或按 Ctrl+C
echo ============================================
echo.

bin\xjweb.exe -addr 127.0.0.1:18080 -data data
pause
