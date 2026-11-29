@echo off
chcp 65001 >nul
title Byone Arena - Setup Database

echo =============================================
echo    BYONE ARENA - SETUP DATABASE
echo =============================================
echo.

if not exist ".env" (
    echo [1/2] Membuat file .env dari .env.example...
    copy .env.example .env >nul
    echo.
    echo    Silakan edit file .env:
    echo    - DB_USER      = user PostgreSQL
    echo    - DB_PASSWORD  = password PostgreSQL
    echo    - DB_NAME      = nama database
    echo.
    echo    Setelah diedit, tutup Notepad lalu tekan ENTER...
    start /wait notepad .env
    echo.
)

echo [2/2] Menjalankan migration...
if exist "byone-migrate.exe" (
    byone-migrate.exe -create-db
) else (
    go run ./cmd/migrate -create-db
)
if %ERRORLEVEL% NEQ 0 (
    echo.
    echo [GAGAL] Periksa error di atas dan file .env.
    pause
    exit /b 1
)

echo.
echo [OK] Database siap.
echo      Jalankan byone-server.exe, lalu buka http://localhost:8080
echo.
pause