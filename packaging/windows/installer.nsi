; =============================================================================
; Installer Byone Arena Server (NSIS)
; Dibangun dari Linux dengan:
;   makensis -DPAYLOAD=... -DOUTFILE=... -DVERSION=1.1.1 installer.nsi
;
; Alur:
;   1. Pengguna mengisi host/port/user/password/nama database.
;   2. Installer menulis .env, menjalankan byone-migrate.exe (baseline).
;   3. Installer memasang Windows Service agar backend auto-start.
; =============================================================================

Unicode true
SetCompressor /SOLID lzma

!ifndef VERSION
  !define VERSION "1.1.1"
!endif
!ifndef PAYLOAD
  !error "PAYLOAD belum di-set (gunakan -DPAYLOAD=/path/ke/payload)"
!endif
!ifndef OUTFILE
  !define OUTFILE "byone-arena-setup.exe"
!endif

!define APPNAME      "Byone Arena"
!define APPDESC      "Server & Database Byone Arena"
!define COMPANY      "Byone Arena"
!define REGKEY       "Software\ByoneArena"
!define UNINSTKEY    "Software\Microsoft\Windows\CurrentVersion\Uninstall\ByoneArena"
!define SERVER_EXE   "byone-server.exe"
!define MIGRATE_EXE  "byone-migrate.exe"
!define SERVICE_NAME "ByoneArenaServer"
!define PORT         "8080"
!ifndef LICENSE_URL
  !define LICENSE_URL "https://license.byonebilling.id"
!endif

Name "${APPNAME} ${VERSION}"
OutFile "${OUTFILE}"
InstallDir "$PROGRAMFILES64\${APPNAME}"
InstallDirRegKey HKLM "${REGKEY}" "InstallDir"
RequestExecutionLevel admin
BrandingText "${APPNAME} ${VERSION}"

Icon "app.ico"
UninstallIcon "app.ico"

VIProductVersion "${VERSION}.0"
VIAddVersionKey /LANG=1033 "ProductName"      "${APPNAME}"
VIAddVersionKey /LANG=1033 "CompanyName"      "${COMPANY}"
VIAddVersionKey /LANG=1033 "FileDescription"  "${APPDESC}"
VIAddVersionKey /LANG=1033 "FileVersion"      "${VERSION}"
VIAddVersionKey /LANG=1033 "ProductVersion"   "${VERSION}"
VIAddVersionKey /LANG=1033 "LegalCopyright"   "Copyright (c) 2026 ${COMPANY}"
VIAddVersionKey /LANG=1033 "OriginalFilename" "byone-arena-setup-${VERSION}.exe"

!include "MUI2.nsh"
!include "nsDialogs.nsh"
!include "LogicLib.nsh"
!define MUI_ABORTWARNING

!define MUI_WELCOMEPAGE_TITLE "Instalasi ${APPNAME} ${VERSION}"
!define MUI_WELCOMEPAGE_TEXT "Installer ini memasang backend ${APPNAME} sebagai Windows Service.$\r$\n$\r$\n\
Yang perlu Anda isi hanya konfigurasi PostgreSQL:$\r$\n\
- Host (default localhost)$\r$\n\
- User database$\r$\n\
- Password database$\r$\n\
- Nama database$\r$\n$\r$\n\
Pengaturan lain (port 8080, lisensi, JWT) sudah disiapkan otomatis."

!define MUI_FINISHPAGE_TITLE "Instalasi selesai"
!define MUI_FINISHPAGE_TEXT "Backend Byone Arena sudah terpasang.$\r$\n$\r$\n\
Buka dashboard di browser:$\r$\n\
http://localhost:8080$\r$\n$\r$\n\
Login awal: admin / admin123 (segera ganti setelah masuk).$\r$\n\
$\r$\n\
Jika opsi auto-start tidak dicentang, jalankan Start Menu > Byone Arena > Start Server.$\r$\n\
Jika server belum terbuka, buka Start Menu > Byone Arena > Setup Database, \
lalu periksa log di C:\ProgramData\ByoneArena\logs\server.log"
!define MUI_FINISHPAGE_SHOWREADME ""
!define MUI_FINISHPAGE_SHOWREADME_NOTCHECKED

; ── Variabel halaman database ───────────────────────────────────────────────
Var DbPage
Var DbHostField
Var DbPortField
Var DbUserField
Var DbPassField
Var DbNameField
Var DB_HOST_VAL
Var DB_PORT_VAL
Var DB_USER_VAL
Var DB_PASS_VAL
Var DB_NAME_VAL
Var MigrationOK

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_COMPONENTS
Page custom DbPageShow DbPageLeave
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "Indonesian"

; ── Halaman konfigurasi database ────────────────────────────────────────────
Function DbPageShow
  ; Upgrade: .env sudah ada, jangan timpa.
  IfFileExists "$INSTDIR\.env" 0 db_page_ready
    Abort

  db_page_ready:
  !insertmacro MUI_HEADER_TEXT "Konfigurasi Database" \
    "Isi kredensial PostgreSQL. Pengaturan lain sudah otomatis."

  nsDialogs::Create 1018
  Pop $DbPage
  ${If} $DbPage == error
    Abort
  ${EndIf}

  ${NSD_CreateLabel} 0 0 100% 30u \
    "Installer akan membuat file .env dan menyiapkan database secara otomatis.$\r$\n\
     Pastikan PostgreSQL sudah terpasang dan berjalan."
  Pop $0

  ${NSD_CreateGroupBox} 0 36u 100% 132u "Koneksi PostgreSQL"
  Pop $0

  ${NSD_CreateLabel} 10u 56u 80u 12u "Host"
  Pop $0
  ${NSD_CreateText} 95u 54u 190u 13u "localhost"
  Pop $DbHostField

  ${NSD_CreateLabel} 10u 76u 80u 12u "Port"
  Pop $0
  ${NSD_CreateText} 95u 74u 190u 13u "5432"
  Pop $DbPortField

  ${NSD_CreateLabel} 10u 96u 80u 12u "User"
  Pop $0
  ${NSD_CreateText} 95u 94u 190u 13u "postgres"
  Pop $DbUserField

  ${NSD_CreateLabel} 10u 116u 80u 12u "Password"
  Pop $0
  ${NSD_CreatePassword} 95u 114u 190u 13u ""
  Pop $DbPassField

  ${NSD_CreateLabel} 10u 136u 80u 12u "Nama database"
  Pop $0
  ${NSD_CreateText} 95u 134u 190u 13u "byone_arena"
  Pop $DbNameField

  ${NSD_CreateLabel} 0 176u 100% 20u \
    "Database akan dibuat otomatis bila belum ada (user perlu hak CREATEDB)."
  Pop $0

  nsDialogs::Show
FunctionEnd

Function DbPageLeave
  ${NSD_GetText} $DbHostField $DB_HOST_VAL
  ${NSD_GetText} $DbPortField $DB_PORT_VAL
  ${NSD_GetText} $DbUserField $DB_USER_VAL
  ${NSD_GetText} $DbPassField $DB_PASS_VAL
  ${NSD_GetText} $DbNameField $DB_NAME_VAL

  ${If} $DB_HOST_VAL == ""
    MessageBox MB_ICONEXCLAMATION "Host database wajib diisi."
    Abort
  ${EndIf}
  ${If} $DB_PORT_VAL == ""
    MessageBox MB_ICONEXCLAMATION "Port database wajib diisi (default 5432)."
    Abort
  ${EndIf}
  ${If} $DB_USER_VAL == ""
    MessageBox MB_ICONEXCLAMATION "User database wajib diisi."
    Abort
  ${EndIf}
  ${If} $DB_PASS_VAL == ""
    MessageBox MB_ICONEXCLAMATION "Password database wajib diisi."
    Abort
  ${EndIf}
  ${If} $DB_NAME_VAL == ""
    MessageBox MB_ICONEXCLAMATION "Nama database wajib diisi."
    Abort
  ${EndIf}
FunctionEnd

; ── Komponen utama ──────────────────────────────────────────────────────────
Section "Server Byone Arena (wajib)" SecCore
  SectionIn RO
  SetShellVarContext all
  SetOutPath "$INSTDIR"

  ; Hentikan versi lama agar file tidak terkunci saat upgrade.
  nsExec::ExecToLog 'sc stop ${SERVICE_NAME}'
  Sleep 1500
  nsExec::ExecToLog 'sc delete ${SERVICE_NAME}'
  nsExec::ExecToLog 'schtasks /Delete /TN "Byone Arena Server" /F'
  nsExec::ExecToLog 'taskkill /F /IM ${SERVER_EXE}'
  Delete "$INSTDIR\migrate.exe"

  ; File payload: exe, baseline, migrations, .env.example, docs, cmd.
  File /r "${PAYLOAD}/*"
  File "${PAYLOAD}\.env.example"

  ; Registry & uninstaller
  WriteRegStr HKLM "${REGKEY}" "InstallDir" "$INSTDIR"
  WriteRegStr HKLM "${REGKEY}" "Version" "${VERSION}"
  WriteRegStr HKLM "${UNINSTKEY}" "DisplayName" "${APPNAME}"
  WriteRegStr HKLM "${UNINSTKEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKLM "${UNINSTKEY}" "Publisher" "${COMPANY}"
  WriteRegStr HKLM "${UNINSTKEY}" "DisplayIcon" "$INSTDIR\${SERVER_EXE}"
  WriteRegStr HKLM "${UNINSTKEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKLM "${UNINSTKEY}" "UninstallString" "$INSTDIR\uninstall.exe"
  WriteRegDWORD HKLM "${UNINSTKEY}" "NoModify" 1
  WriteRegDWORD HKLM "${UNINSTKEY}" "NoRepair" 1
  WriteUninstaller "$INSTDIR\uninstall.exe"

  ; ── Buat .env hanya untuk instalasi baru ────────────────────────────────
  IfFileExists "$INSTDIR\.env" env_done
    FileOpen $0 "$INSTDIR\.env" w
    FileWrite $0 "# Byone Arena - dibuat otomatis oleh installer$\r$\n"
    FileWrite $0 "APP_NAME=Byone Arena$\r$\n"
    FileWrite $0 "APP_VERSION=${VERSION}$\r$\n"
    FileWrite $0 "APP_ENV=production$\r$\n"
    FileWrite $0 "PORT=${PORT}$\r$\n"
    FileWrite $0 "LOG_LEVEL=info$\r$\n"
    FileWrite $0 "$\r$\n"
    FileWrite $0 "DB_HOST=$DB_HOST_VAL$\r$\n"
    FileWrite $0 "DB_PORT=$DB_PORT_VAL$\r$\n"
    FileWrite $0 "DB_USER=$DB_USER_VAL$\r$\n"
    FileWrite $0 "DB_PASSWORD=$DB_PASS_VAL$\r$\n"
    FileWrite $0 "DB_NAME=$DB_NAME_VAL$\r$\n"
    FileWrite $0 "DB_SSLMODE=disable$\r$\n"
    FileWrite $0 "$\r$\n"
    FileWrite $0 "SP_PREFIX=byone$\r$\n"
    FileWrite $0 "JWT_SECRET=$\r$\n"
    FileWrite $0 "JWT_EXPIRE_HOURS=24$\r$\n"
    FileWrite $0 "$\r$\n"
    FileWrite $0 "LICENSE_SERVER_URL=${LICENSE_URL}$\r$\n"
    FileWrite $0 "LICENSE_HTTP_TIMEOUT_SECONDS=10$\r$\n"
    FileWrite $0 "LICENSE_HEARTBEAT_MINUTES=30$\r$\n"
    FileClose $0
  env_done:
    ; Batasi akses: hanya SYSTEM dan Administrators (SID, aman untuk semua bahasa).
    nsExec::ExecToLog 'icacls "$INSTDIR\.env" /inheritance:r /grant:r *S-1-5-18:(F) *S-1-5-32-544:(F)'

  ; ── Migrasi database ────────────────────────────────────────────────────
  DetailPrint "Menyiapkan database (baseline + migration)..."
  nsExec::ExecToStack '"$INSTDIR\${MIGRATE_EXE}" -create-db'
  Pop $0 ; return code
  Pop $1 ; output
  FileOpen $2 "$INSTDIR\setup-database.log" w
  FileWrite $2 "$1"
  FileClose $2
  StrCpy $MigrationOK "1"
  ${If} $0 != 0
    StrCpy $MigrationOK "0"
    MessageBox MB_ICONEXCLAMATION|MB_OK \
      "Setup database gagal.$\r$\n$\r$\n\
       Periksa kembali password/nama database, lalu jalankan:$\r$\n\
       Start Menu > Byone Arena > Setup Database.$\r$\n$\r$\n\
       Detail: $INSTDIR\setup-database.log"
  ${EndIf}

  ; Pastikan folder data runtime bisa diakses Windows Service (LocalSystem).
  ReadEnvStr $0 "PROGRAMDATA"
  ${If} $0 == ""
    StrCpy $0 "C:\ProgramData"
  ${EndIf}
  nsExec::ExecToLog 'icacls "$0\ByoneArena" /grant *S-1-5-18:(OI)(CI)F /T'

  ; Shortcut Start Menu
  CreateDirectory "$SMPROGRAMS\${APPNAME}"
  CreateShortCut "$SMPROGRAMS\${APPNAME}\Start Server.lnk" "$INSTDIR\start-server.cmd" "" "$INSTDIR\${SERVER_EXE}" 0
  CreateShortCut "$SMPROGRAMS\${APPNAME}\Setup Database.lnk" "$INSTDIR\run-migrate.cmd" "" "$INSTDIR\${MIGRATE_EXE}" 0
  CreateShortCut "$SMPROGRAMS\${APPNAME}\Folder Server.lnk" "$INSTDIR"
  CreateShortCut "$SMPROGRAMS\${APPNAME}\Uninstall.lnk" "$INSTDIR\uninstall.exe"
  WriteINIStr "$SMPROGRAMS\${APPNAME}\Buka Dashboard.url" "InternetShortcut" "URL" "http://localhost:${PORT}"

  ; Firewall: izinkan port server untuk aplikasi kasir/TV di LAN.
  nsExec::ExecToLog 'netsh advfirewall firewall delete rule name="${APPNAME} Server"'
  nsExec::ExecToLog 'netsh advfirewall firewall delete rule name="${APPNAME} Discovery"'
  nsExec::ExecToLog 'netsh advfirewall firewall add rule name="${APPNAME} Server" dir=in action=allow protocol=TCP localport=${PORT} profile=private,domain'
  nsExec::ExecToLog 'netsh advfirewall firewall add rule name="${APPNAME} Discovery" dir=in action=allow protocol=UDP localport=47823 profile=private,domain'
SectionEnd

; ── Windows Service (auto-start) ────────────────────────────────────────────
Section "Jalankan backend otomatis saat Windows menyala" SecAuto
  ${If} $MigrationOK != "1"
    DetailPrint "Service tidak dipasang karena migrasi database belum berhasil."
  ${Else}
    nsExec::ExecToLog '"$SYSDIR\cmd.exe" /C ""$INSTDIR\install-service.cmd" -quiet"'
    Pop $0
    Sleep 2000

    ; Tunggu backend benar-benar merespons /health (maksimal 10 detik).
    nsExec::ExecToLog 'powershell -NoProfile -ExecutionPolicy Bypass -Command "for($$i=0;$$i -lt 20;$$i++){try{$$r=Invoke-WebRequest -UseBasicParsing -Uri http://127.0.0.1:${PORT}/health -TimeoutSec 2; if($$r.StatusCode -eq 200){exit 0}}catch{}; Start-Sleep -Milliseconds 500}; exit 1"'
    Pop $1
    ${If} $1 != 0
      MessageBox MB_ICONEXCLAMATION|MB_OK \
        "Service sudah terpasang, tetapi backend belum merespons.$\r$\n$\r$\n\
         Periksa log: C:\ProgramData\ByoneArena\logs\server.log$\r$\n\
         lalu jalankan Start Menu > Byone Arena > Setup Database."
    ${EndIf}
  ${EndIf}
SectionEnd

!insertmacro MUI_FUNCTION_DESCRIPTION_BEGIN
  !insertmacro MUI_DESCRIPTION_TEXT ${SecCore} "Memasang server, migration runner, baseline database, dan panduan."
  !insertmacro MUI_DESCRIPTION_TEXT ${SecAuto} "Mendaftarkan backend sebagai Windows Service agar otomatis hidup setelah reboot."
!insertmacro MUI_FUNCTION_DESCRIPTION_END

; ── Uninstall ───────────────────────────────────────────────────────────────
Section "Uninstall"
  SetShellVarContext all

  nsExec::ExecToLog 'sc stop ${SERVICE_NAME}'
  Sleep 2000
  nsExec::ExecToLog 'sc delete ${SERVICE_NAME}'
  nsExec::ExecToLog 'schtasks /Delete /TN "Byone Arena Server" /F'
  nsExec::ExecToLog 'taskkill /F /IM ${SERVER_EXE}'
  nsExec::ExecToLog 'netsh advfirewall firewall delete rule name="${APPNAME} Server"'
  nsExec::ExecToLog 'netsh advfirewall firewall delete rule name="${APPNAME} Discovery"'

  Delete "$SMPROGRAMS\${APPNAME}\Start Server.lnk"
  Delete "$SMPROGRAMS\${APPNAME}\Setup Database.lnk"
  Delete "$SMPROGRAMS\${APPNAME}\Folder Server.lnk"
  Delete "$SMPROGRAMS\${APPNAME}\Buka Dashboard.url"
  Delete "$SMPROGRAMS\${APPNAME}\Uninstall.lnk"
  RMDir "$SMPROGRAMS\${APPNAME}"

  ; Data runtime (JWT + log). Database PostgreSQL TIDAK dihapus.
  ReadEnvStr $0 "PROGRAMDATA"
  ${If} $0 == ""
    StrCpy $0 "C:\ProgramData"
  ${EndIf}
  RMDir /r "$0\ByoneArena"

  DeleteRegKey HKLM "${UNINSTKEY}"
  DeleteRegKey HKLM "${REGKEY}"

  ; .env berisi password database. Tanya dulu sebelum dihapus.
  MessageBox MB_YESNO|MB_ICONQUESTION|MB_DEFBUTTON2 \
    "Hapus juga file .env (berisi password database)?$\r$\n\
     Pilih No bila ingin menyimpannya untuk instalasi ulang." \
    IDNO keep_env
  Delete "$INSTDIR\.env"
  keep_env:

  Delete "$INSTDIR\*.exe"
  Delete "$INSTDIR\*.cmd"
  Delete "$INSTDIR\*.md"
  Delete "$INSTDIR\*.txt"
  Delete "$INSTDIR\.env.example"
  Delete "$INSTDIR\setup-database.log"
  RMDir /r "$INSTDIR\migrations"
  RMDir /r "$INSTDIR\migrations_baseline"
  RMDir /r "$INSTDIR\docs"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"
SectionEnd