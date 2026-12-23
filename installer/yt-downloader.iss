; yt-downloader setup — Inno Setup 6
; Устанавливает сервер загрузок + копию расширения, включает автозапуск.

#define MyAppName "YouTube Downloader"
#define MyAppVersion "1.2.0"
#define MyAppExeName "yt-downloader.exe"

[Setup]
AppId={{A2AAD5F4-C926-4150-A502-092B959AC826}}
AppName={#MyAppName}
AppVersion={#MyAppVersion}
AppPublisher=yt-downloader
DefaultDirName={localappdata}\yt-downloader
DefaultGroupName={#MyAppName}
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
OutputDir=.
OutputBaseFilename=yt-downloader-setup
SetupIconFile=..\app.ico
Compression=lzma2/max
SolidCompression=yes
WizardStyle=modern
UninstallDisplayIcon={app}\{#MyAppExeName}
CloseApplicationsFilter=*.exe

[Languages]
Name: "russian"; MessagesFile: "compiler:Languages\Russian.isl"

[Files]
Source: "..\yt-downloader.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\bin\yt-dlp.exe"; DestDir: "{app}\bin"; Flags: ignoreversion
Source: "..\bin\deno.exe"; DestDir: "{app}\bin"; Flags: ignoreversion
Source: "..\bin\ffmpeg.exe"; DestDir: "{app}\bin"; Flags: ignoreversion
Source: "..\README.md"; DestDir: "{app}"; Flags: ignoreversion
Source: "instruction.html"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\yt-proxy-extension\*"; DestDir: "{app}\extension"; Flags: ignoreversion recursesubdirs createallsubdirs

[Icons]
Name: "{group}\{#MyAppName}"; Filename: "{app}\{#MyAppExeName}"
Name: "{group}\Инструкция по подключению расширения"; Filename: "{app}\instruction.html"
Name: "{userdesktop}\{#MyAppName}"; Filename: "{app}\{#MyAppExeName}"; Tasks: desktopicon

[Tasks]
Name: "desktopicon"; Description: "Создать ярлык на рабочем столе"; Flags: unchecked
Name: "autostart"; Description: "Запускать сервер автоматически при входе в Windows (рекомендуется)"; Flags: checkedonce
Name: "startnow"; Description: "Запустить сервер сразу после установки"; Flags: checkedonce

[Registry]
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "yt-downloader"; ValueData: """{app}\{#MyAppExeName}"""; Tasks: autostart; Flags: uninsdeletevalue

[Run]
Filename: "{app}\{#MyAppExeName}"; Tasks: startnow; Flags: nowait postinstall
Filename: "{app}\instruction.html"; Description: "Открыть инструкцию по подключению расширения"; Tasks: startnow; Flags: postinstall shellexec skipifsilent

[UninstallRun]
Filename: "taskkill"; Parameters: "/F /IM yt-downloader.exe"; Flags: runhidden; RunOnceId: "KillSrv"

[UninstallDelete]
Type: filesandordirs; Name: "{app}\extension"
Type: filesandordirs; Name: "{app}\bin"
Type: filesandordirs; Name: "{app}\.tmp"
