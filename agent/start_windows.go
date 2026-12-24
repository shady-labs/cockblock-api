package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
)

const binaryName = "downbad-agent.exe"

func agentDir() (string, error) {
	base := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(base) {
		return "", errors.New("LOCALAPPDATA unavailable")
	}
	return filepath.Join(base, "DownBadAgent"), nil
}

func shortcut(dir, action string) error {
	cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", `
 $ErrorActionPreference='Stop'
 $exe=Join-Path $env:DOWNBAD_HOME 'downbad-agent.exe'
 $link=Join-Path ([Environment]::GetFolderPath('Startup')) 'Down Bad Agent.lnk'
 $running=Get-Process -Name downbad-agent -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $exe -and $_.Id -ne [int]$env:DOWNBAD_PARENT }
 if ($env:DOWNBAD_ACTION -eq 'remove') {
   if(Test-Path -LiteralPath $link){ Remove-Item -LiteralPath $link }
   if ($running) { $running | Stop-Process }
 } else {
   $s=(New-Object -ComObject WScript.Shell).CreateShortcut($link)
   $s.TargetPath=$exe
   $s.Arguments='run'
   $s.WorkingDirectory=$env:DOWNBAD_HOME
   $s.WindowStyle=7
   $s.Save()
   if (!$running) { Start-Process -FilePath $exe -ArgumentList 'run' -WorkingDirectory $env:DOWNBAD_HOME -WindowStyle Minimized }
 }`)
	cmd.Env = append(os.Environ(), "DOWNBAD_HOME="+dir, "DOWNBAD_ACTION="+action, "DOWNBAD_PARENT="+strconv.Itoa(os.Getpid()))
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
func start(dir string) error { return shortcut(dir, "start") }
func stop(dir string) error  { return shortcut(dir, "remove") }
