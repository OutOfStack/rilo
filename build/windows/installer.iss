; make installer passes AppVersion.
[Setup]
AppId={{5C0E6B7B-6C0B-4B0E-9A55-0D3F6E1B7A42}
AppName=Rilo
AppVersion={#AppVersion}
AppVerName=Rilo {#AppVersion}
AppPublisher=OutOfStack
AppPublisherURL=https://github.com/OutOfStack/rilo
; Closing Rilo for the user could interrupt a transaction. See RiloClosed.
CloseApplications=no
VersionInfoVersion={#AppVersion}
DefaultDirName={autopf}\Rilo
DisableProgramGroupPage=yes
PrivilegesRequired=admin
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0.17763
SetupIconFile=icon.ico
UninstallDisplayIcon={app}\Rilo.exe
WizardStyle=modern
OutputDir=..\bin
OutputBaseFilename=Rilo-{#AppVersion}-windows-x64-setup

[Tasks]
Name: desktopicon; Description: "{cm:CreateDesktopIcon}"; Flags: unchecked

[Files]
Source: "..\bin\Rilo.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\skills\rilo\SKILL.md"; DestDir: "{app}\skills\rilo"; Flags: ignoreversion
Source: "..\bin\LICENSE.txt"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\bin\THIRD-PARTY-NOTICES.txt"; DestDir: "{app}"; Flags: ignoreversion

Source: "..\bin\MicrosoftEdgeWebview2Setup.exe"; Flags: dontcopy

[Icons]
Name: "{autoprograms}\Rilo"; Filename: "{app}\Rilo.exe"
Name: "{autodesktop}\Rilo"; Filename: "{app}\Rilo.exe"; Tasks: desktopicon

[Run]
Filename: "{app}\Rilo.exe"; Description: "{cm:LaunchProgram,Rilo}"; Flags: nowait postinstall skipifsilent

[Code]
// Windows refuses write access to a running program. Copies in other folders do not matter.
function InstalledRiloRuns: Boolean;
var
  Stream: TFileStream;
begin
  Result := FileExists(ExpandConstant('{app}\Rilo.exe'));
  if Result then
    try
      Stream := TFileStream.Create(ExpandConstant('{app}\Rilo.exe'), fmOpenReadWrite or fmShareDenyNone);
      Stream.Free;
      Result := False;
    except
    end;
end;

function RiloClosed: Boolean;
begin
  Result := True;
  while Result and InstalledRiloRuns do
    Result := SuppressibleMsgBox('Setup cannot change Rilo.exe. Close Rilo if it is open, then try again.', mbError, MB_RETRYCANCEL, IDCANCEL) = IDRETRY;
end;

function InitializeUninstall: Boolean;
begin
  Result := RiloClosed;
end;

function HasWebView2: Boolean;
var
  Version: String;
begin
  Result := (RegQueryStringValue(HKLM32, 'SOFTWARE\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}', 'pv', Version)
    or RegQueryStringValue(HKCU, 'SOFTWARE\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}', 'pv', Version))
    and (Version <> '') and (Version <> '0.0.0.0');
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Code: Integer;
begin
  Result := '';
  if not RiloClosed then
    Result := 'Rilo.exe is in use or cannot be changed.'
  else if not HasWebView2 then
  begin
    ExtractTemporaryFile('MicrosoftEdgeWebview2Setup.exe');
    if not Exec(ExpandConstant('{tmp}\MicrosoftEdgeWebview2Setup.exe'), '/silent /install', '', SW_HIDE, ewWaitUntilTerminated, Code) or (Code <> 0) then
      Result := 'The Microsoft WebView2 runtime could not be installed. Check your internet connection, or install it from Microsoft and run this setup again.';
  end;
end;
