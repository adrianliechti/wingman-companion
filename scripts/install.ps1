# Installs the built Wingman.exe for the current user, adds it to the Start
# Menu and starts it. Run through `task install`.
$ErrorActionPreference = 'Stop'

$dir = Join-Path $env:LOCALAPPDATA 'Programs\Wingman'
$exe = Join-Path $dir 'Wingman.exe'

# A running copy holds the file open: ask it to close, then end it.
Get-Process -Name Wingman -ErrorAction SilentlyContinue |
    Where-Object { $_.Path -eq $exe } |
    ForEach-Object {
        $_.CloseMainWindow() | Out-Null
        if (-not $_.WaitForExit(10000)) { $_.Kill(); $_.WaitForExit() }
    }

New-Item -ItemType Directory -Force -Path $dir | Out-Null
Copy-Item -Force -Path 'app\build\bin\Wingman.exe' -Destination $exe

$shell = New-Object -ComObject WScript.Shell
$link = $shell.CreateShortcut((Join-Path ([Environment]::GetFolderPath('Programs')) 'Wingman.lnk'))
$link.TargetPath = $exe
$link.WorkingDirectory = $dir
$link.Description = 'Wingman'
$link.Save()

Start-Process -FilePath $exe
Write-Host "Installed $exe"
