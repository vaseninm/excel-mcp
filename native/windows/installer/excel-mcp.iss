; Inno Setup 6.3 or newer. scripts/package-windows.mjs prepares the folder with
; the programs and passes AppVersion, SourceFolder, OutputFolder.
#ifndef AppVersion
  #error AppVersion is required
#endif

[Setup]
AppId={{6B0B5C0B-3C1E-4E0C-9C44-0A7B2C6B5D31}
AppName=Excel MCP
AppVersion={#AppVersion}
AppVerName=Excel MCP {#AppVersion}
VersionInfoVersion={#AppVersion}
; The engine accepts exactly this folder of the current user.
DefaultDirName={localappdata}\Programs\Excel MCP
DisableDirPage=yes
UsePreviousAppDir=no
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0.17763
AppMutex=Local\ExcelMCPWindow
CloseApplications=no
RestartApplications=no
WizardStyle=modern
SetupIconFile={#SourceFolder}\excel-mcp.ico
UninstallDisplayIcon={app}\Excel MCP.exe
OutputDir={#OutputFolder}
OutputBaseFilename=ExcelMCP-{#AppVersion}-windows-x64
Compression=lzma2
SolidCompression=yes

[Languages]
Name: "ru"; MessagesFile: "compiler:Languages\Russian.isl"

[Files]
Source: "{#SourceFolder}\excel-live-mcp.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SourceFolder}\excel-live-mcp-service.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SourceFolder}\Excel MCP.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SourceFolder}\NOTICE"; DestDir: "{app}"; Flags: ignoreversion

[InstallDelete]
; Programs of the previous version which an assistant was still running.
Type: files; Name: "{app}\*.old"

[UninstallDelete]
Type: files; Name: "{app}\*.old"

[Icons]
Name: "{userprograms}\Excel MCP"; Filename: "{app}\Excel MCP.exe"

[Run]
Filename: "{app}\Excel MCP.exe"; Parameters: "/updated"; Description: "Открыть Excel MCP и подключить приложения"; Flags: nowait postinstall skipifsilent

[Code]
function Engine(const Action: String; var Code: Integer): Boolean;
begin
  Result := Exec(ExpandConstant('{app}\excel-live-mcp.exe'), 'windows-setup ' + Action, ExpandConstant('{app}'), SW_HIDE, ewWaitUntilTerminated, Code);
end;

{ Windows lets a running program be renamed but not replaced. Assistants keep
  theirs until they are restarted. }
function SetProgramAside(const Name: String): Boolean;
var
  Current: String;
begin
  Current := ExpandConstant('{app}\') + Name;
  Result := not FileExists(Current) or DeleteFile(Current) or
    RenameFile(Current, Current + '.' + GetDateTimeString('yyyymmddhhnnss', #0, #0) + '.old');
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Code: Integer;
begin
  Result := '';
  if FileExists(ExpandConstant('{app}\excel-live-mcp.exe')) then
  begin
    if not Engine('stop', Code) or (Code <> 0) then
    begin
      { Damaged data must not lock the user out of a new version. }
      if SuppressibleMsgBox('Не удалось остановить службу Excel MCP. Обычно помогает закрыть Excel MCP и повторить. Всё равно заменить файлы программы?', mbConfirmation, MB_YESNO or MB_DEFBUTTON2, IDNO) <> IDYES then
      begin
        Result := 'Служба Excel MCP не остановлена. Файлы не изменены.';
        exit;
      end;
    end;
  end;
  if not SetProgramAside('excel-live-mcp.exe') or not SetProgramAside('excel-live-mcp-service.exe') then
    Result := 'Файлы Excel MCP заняты. Закройте ассистентов и повторите.';
end;

procedure RemoveSetup;
var
  Code: Integer;
begin
  if not FileExists(ExpandConstant('{app}\excel-live-mcp.exe')) then
    exit;
  if not Engine('uninstall', Code) then
    Code := 1;
  { 3: everything is removed except entries the user has changed by hand. }
  if Code = 3 then
  begin
    if SuppressibleMsgBox('Запись Excel MCP в настройках одного из приложений изменена вручную, занята или не читается, поэтому мы её не удалили. Оставить её и закончить удаление?', mbConfirmation, MB_YESNO, IDYES) <> IDYES then
      Abort;
    if not Engine('uninstall-keep-entries', Code) then
      Code := 1;
  end;
  if Code = 0 then
    exit;
  if SuppressibleMsgBox('Не удалось убрать всё, что добавил Excel MCP. Закройте Excel и ассистентов, согласитесь на удаление сертификата в окне Windows и повторите удаление.' + #13#10#13#10 +
    'Удалить сейчас только файлы программы? Тогда могут остаться сертификат, автозапуск, надстройка, записи в приложениях и папка excel-live-mcp в локальных данных.', mbError, MB_YESNO or MB_DEFBUTTON2, IDNO) <> IDYES then
    Abort;
end;

{ Runs after the user has confirmed; Abort here leaves the program in place. }
procedure CurUninstallStepChanged(Step: TUninstallStep);
begin
  if Step = usUninstall then
    RemoveSetup;
end;
