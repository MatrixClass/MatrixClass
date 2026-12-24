Unicode True
ManifestDPIAware True
RequestExecutionLevel admin
!include LogicLib.nsh
!include MUI2.nsh
!include WinVer.nsh
!if "${APP_ROLE}" == "student"
  !include nsDialogs.nsh
!endif

!ifndef APP_VERSION
  !define APP_VERSION "0.1.0"
!endif
!ifndef APP_ARCH
  !define APP_ARCH "amd64"
!endif
!ifndef APP_ROLE
  !define APP_ROLE "teacher"
!endif
!ifndef STAGE_DIR
  !error "STAGE_DIR is required"
!endif
!ifndef OUT_FILE
  !error "OUT_FILE is required"
!endif

!if "${APP_ROLE}" == "student"
  !define APP_LABEL "学生端"
  !define APP_EXECUTABLE "matrixclass-student.exe"
  !define APP_ICON "matrixclass-student.ico"
  !define APP_REGKEY "MatrixClassStudent"
  !define APP_INSTALL_DIR "$PROGRAMFILES64\MatrixClass\Student"
  !define MUI_ICON "${STAGE_DIR}\matrixclass-student.ico"
  !define MUI_UNICON "${STAGE_DIR}\matrixclass-student.ico"
!else
  !define APP_LABEL "教师端"
  !define APP_EXECUTABLE "matrixclass-teacher.exe"
  !define APP_ICON "matrixclass-teacher.ico"
  !define APP_REGKEY "MatrixClassTeacher"
  !define APP_INSTALL_DIR "$PROGRAMFILES64\MatrixClass\Teacher"
  !define MUI_ICON "${STAGE_DIR}\matrixclass-teacher.ico"
  !define MUI_UNICON "${STAGE_DIR}\matrixclass-teacher.ico"
!endif

!if "${APP_ROLE}" == "student"
  Var UninstallPasswordDialog
  Var UninstallPasswordEdit
  Var UninstallPasswordAttempts
!endif

!define MUI_ABORTWARNING
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!if "${APP_ROLE}" == "teacher"
  !define MUI_FINISHPAGE_RUN "$INSTDIR\${APP_EXECUTABLE}"
  !define MUI_FINISHPAGE_RUN_TEXT "启动矩联电子教室教师端"
!endif
!insertmacro MUI_PAGE_FINISH
!if "${APP_ROLE}" == "student"
  UninstPage custom un.UninstallPasswordPage un.UninstallPasswordLeave
!endif
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_UNPAGE_FINISH
!insertmacro MUI_LANGUAGE "SimpChinese"

Name "矩联电子教室 MatrixClass ${APP_LABEL}"
OutFile "${OUT_FILE}"
InstallDir "${APP_INSTALL_DIR}"
InstallDirRegKey HKLM "Software\${APP_REGKEY}" "InstallDir"
ShowInstDetails show
ShowUnInstDetails show

VIProductVersion "${APP_VERSION}.0"
VIAddVersionKey "ProductName" "矩联电子教室 MatrixClass ${APP_LABEL}"
VIAddVersionKey "CompanyName" "矩联电子教室 MatrixClass"
VIAddVersionKey "FileDescription" "矩联电子教室 MatrixClass ${APP_LABEL}安装程序"
VIAddVersionKey "FileVersion" "${APP_VERSION}"
VIAddVersionKey "ProductVersion" "${APP_VERSION}"

!ifndef LEGACY_WINDOWS
Function .onInit
  ${IfNot} ${AtLeastWin10}
    MessageBox MB_ICONSTOP|MB_OK "本安装包需要 Windows 10 及以上。$\nWindows 7 / 8.1 请使用文件名带 win7 的安装包。"
    Abort
  ${EndIf}
FunctionEnd
!endif

!if "${APP_ROLE}" == "student"
Function .onInstSuccess
  ; 优先启动守护进程：它会拉起学生端并持续守望（学生端已在运行时不重复启动）。
  IfFileExists "$INSTDIR\matrixclass-guard.exe" 0 student_inst_direct
  Exec '"$INSTDIR\matrixclass-guard.exe" -student "$INSTDIR\matrixclass-student.exe"'
  Return
student_inst_direct:
  Exec '"$INSTDIR\matrixclass-student.exe"'
FunctionEnd

; Uninstaller password page: asks for the student exit password before the
; uninstaller can continue. Verification is delegated to the installed student
; binary (salted PBKDF2 hash in %ProgramData%); the password travels through an
; environment variable so it never appears in a process command line.
Function un.UninstallPasswordPage
  !insertmacro MUI_HEADER_TEXT "卸载验证" "请输入学生端退出密码后再继续卸载。"
  nsDialogs::Create 1018
  Pop $UninstallPasswordDialog
  ${If} $UninstallPasswordDialog == error
    Abort
  ${EndIf}

  ${NSD_CreateLabel} 0 0 100% 24u "为防止误卸载或被学生绕过，卸载学生端前需要输入退出密码（与退出学生端、进入参数设置所用密码相同）。"
  Pop $0
  ${NSD_CreatePassword} 0 30u 100% 12u ""
  Pop $UninstallPasswordEdit
  ${NSD_SetFocus} $UninstallPasswordEdit

  nsDialogs::Show
FunctionEnd

Function un.UninstallPasswordLeave
  ${NSD_GetText} $UninstallPasswordEdit $0
  ${If} $0 == ""
    MessageBox MB_ICONEXCLAMATION|MB_OK "请输入学生端退出密码。"
    Abort
  ${EndIf}

  ; Fail closed: if the verifier binary is missing, refuse to uninstall.
  IfFileExists "$INSTDIR\matrixclass-student.exe" 0 un_pwd_verifier_missing

  System::Call 'kernel32::SetEnvironmentVariableW(w "MATRIXCLASS_UNINSTALL_PASSWORD", w "$0")i'
  ClearErrors
  ExecWait '"$INSTDIR\matrixclass-student.exe" --verify-uninstall-password' $1
  System::Call 'kernel32::SetEnvironmentVariableW(w "MATRIXCLASS_UNINSTALL_PASSWORD", p 0)i'
  IfErrors un_pwd_verifier_missing
  StrCmp $1 "0" un_pwd_accept
  StrCmp $1 "3" un_pwd_legacy_hash

  IntOp $UninstallPasswordAttempts $UninstallPasswordAttempts + 1
  ${If} $UninstallPasswordAttempts >= 5
    MessageBox MB_ICONSTOP|MB_OK "退出密码连续错误次数过多，已取消卸载。"
    Quit
  ${EndIf}
  MessageBox MB_ICONSTOP|MB_OK "退出密码错误，请重新输入。"
  Abort

un_pwd_legacy_hash:
  MessageBox MB_ICONSTOP|MB_OK "检测到旧版本未加盐的退出密码，无法用于卸载校验。请先启动一次学生端并输入退出密码完成升级，再重新卸载。"
  Abort

un_pwd_accept:
  ${NSD_SetText} $UninstallPasswordEdit ""
  Return

un_pwd_verifier_missing:
  MessageBox MB_ICONSTOP|MB_OK "学生端退出密码验证失败或校验程序缺失，已取消卸载。"
  Abort
FunctionEnd

Function un.onInit
  IfFileExists "$INSTDIR\matrixclass-student.exe" 0 un_pwd_init_missing
  IfSilent un_pwd_silent_check
  Return

un_pwd_silent_check:
  ; A silent uninstall cannot show the password page. It is only allowed when
  ; the caller supplies the password in MATRIXCLASS_UNINSTALL_PASSWORD.
  ClearErrors
  ExecWait '"$INSTDIR\matrixclass-student.exe" --verify-uninstall-password' $0
  IfErrors un_pwd_silent_failed
  StrCmp $0 "0" un_pwd_init_ok
un_pwd_silent_failed:
  MessageBox MB_ICONSTOP|MB_OK "静默卸载需要先设置环境变量 MATRIXCLASS_UNINSTALL_PASSWORD 为正确的学生端退出密码，已取消卸载。" /SD IDOK
  Abort

un_pwd_init_missing:
  MessageBox MB_ICONSTOP|MB_OK "学生端退出密码验证失败或校验程序缺失，已取消卸载。" /SD IDOK
  Abort

un_pwd_init_ok:
FunctionEnd
!endif

Section "矩联电子教室 MatrixClass ${APP_LABEL} ${APP_ARCH}"
  SetOutPath "$INSTDIR"
  SetOverwrite on
!if "${APP_ROLE}" == "student"
  ; 升级安装时先停掉旧的守护进程，否则 matrixclass-guard.exe 无法替换。
  ; 学生端（如果正在运行）不受影响，新守护进程启动后会接管它。
  nsExec::ExecToLog '"$SYSDIR\taskkill.exe" /F /IM matrixclass-guard.exe'
!endif
  ClearErrors
  File /oname=${APP_EXECUTABLE}.new "${STAGE_DIR}\${APP_EXECUTABLE}"
  ${If} ${Errors}
    MessageBox MB_ICONSTOP|MB_OK "无法解包新版程序，原程序未修改。请检查磁盘空间和目录权限。"
    Abort
  ${EndIf}
  File "${STAGE_DIR}\${APP_ICON}"
  File "${STAGE_DIR}\matrixclass-${APP_ROLE}.png"
  File "${STAGE_DIR}\README.md"

replace_program:
  IfFileExists "$INSTDIR\${APP_EXECUTABLE}" 0 first_install
  ClearErrors
  Delete "$INSTDIR\${APP_EXECUTABLE}.previous"
  IfErrors replace_failed
  System::Call 'kernel32::ReplaceFileW(w "$INSTDIR\${APP_EXECUTABLE}", w "$INSTDIR\${APP_EXECUTABLE}.new", w "$INSTDIR\${APP_EXECUTABLE}.previous", i 0, p 0, p 0)i.r0'
  StrCmp $0 0 restore_program program_ready
restore_program:
  IfFileExists "$INSTDIR\${APP_EXECUTABLE}" replace_failed
  IfFileExists "$INSTDIR\${APP_EXECUTABLE}.previous" 0 replace_failed
  ClearErrors
  Rename "$INSTDIR\${APP_EXECUTABLE}.previous" "$INSTDIR\${APP_EXECUTABLE}"
  IfErrors recovery_failed replace_failed
first_install:
  ClearErrors
  Rename "$INSTDIR\${APP_EXECUTABLE}.new" "$INSTDIR\${APP_EXECUTABLE}"
  IfErrors replace_failed program_ready
replace_failed:
  MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "无法替换程序。请保存工作并退出${APP_LABEL}后重试，或取消安装。" /SD IDCANCEL IDRETRY replace_program
  Delete "$INSTDIR\${APP_EXECUTABLE}.new"
  Abort
recovery_failed:
  MessageBox MB_ICONSTOP|MB_OK "无法恢复原程序，请保留 $INSTDIR\${APP_EXECUTABLE}.previous 并联系管理员。" /SD IDOK
  Abort
program_ready:
!if "${APP_ROLE}" == "student"
  ; 学生端守护进程（matrixclass-guard.exe）：防学生杀进程、崩溃自动重启。
  File /oname=matrixclass-guard.exe "${STAGE_DIR}\matrixclass-guard.exe"
  ${If} ${Errors}
    MessageBox MB_ICONSTOP|MB_OK "无法解包守护进程文件，请检查磁盘空间和目录权限。"
    Abort
  ${EndIf}
!endif

  WriteRegStr HKLM "Software\${APP_REGKEY}" "InstallDir" "$INSTDIR"
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\${APP_REGKEY}" "DisplayName" "矩联电子教室 MatrixClass ${APP_LABEL}"
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\${APP_REGKEY}" "DisplayVersion" "${APP_VERSION}"
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\${APP_REGKEY}" "Publisher" "矩联电子教室 MatrixClass"
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\${APP_REGKEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\${APP_REGKEY}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegDWORD HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\${APP_REGKEY}" "NoModify" 1
  WriteRegDWORD HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\${APP_REGKEY}" "NoRepair" 1

  CreateDirectory "$SMPROGRAMS\MatrixClass"
  CreateShortCut "$SMPROGRAMS\MatrixClass\MatrixClass ${APP_LABEL}.lnk" "$INSTDIR\${APP_EXECUTABLE}" "" "$INSTDIR\${APP_ICON}"
  CreateShortCut "$DESKTOP\MatrixClass ${APP_LABEL}.lnk" "$INSTDIR\${APP_EXECUTABLE}" "" "$INSTDIR\${APP_ICON}"
  WriteUninstaller "$INSTDIR\uninstall.exe"

!if "${APP_ROLE}" == "student"
  ; 开机自启：学生机断电重启后无人登录操作，学生端必须自己起来。HKLM Run
  ; 在 Win7/10/11 都可用，且不需要额外的服务或计划任务权限。安装了守护
  ; 进程时由守护进程拉起学生端（守护进程自己也会看住学生端）。
  IfFileExists "$INSTDIR\matrixclass-guard.exe" 0 student_autostart_direct
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Run" "MatrixClassStudent" '"$INSTDIR\matrixclass-guard.exe" -student "$INSTDIR\matrixclass-student.exe" -autostart'
  Goto student_autostart_done
student_autostart_direct:
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Run" "MatrixClassStudent" '"$INSTDIR\matrixclass-student.exe" -autostart'
student_autostart_done:
!endif
SectionEnd

Section "Uninstall"
!if "${APP_ROLE}" == "student"
  DeleteRegValue HKLM "Software\Microsoft\Windows\CurrentVersion\Run" "MatrixClassStudent"
  ; 停止守护进程和学生端，否则学生端被杀后会立即被守护拉起、文件删不掉。
  nsExec::ExecToLog '"$SYSDIR\taskkill.exe" /F /IM matrixclass-guard.exe'
  nsExec::ExecToLog '"$SYSDIR\taskkill.exe" /F /IM matrixclass-student.exe'
  Sleep 300
!endif
  Delete "$DESKTOP\MatrixClass ${APP_LABEL}.lnk"
  Delete "$SMPROGRAMS\MatrixClass\MatrixClass ${APP_LABEL}.lnk"
  RMDir "$SMPROGRAMS\MatrixClass"
  DeleteRegKey HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\${APP_REGKEY}"
  DeleteRegKey HKLM "Software\${APP_REGKEY}"
  RMDir /r "$INSTDIR"
SectionEnd
