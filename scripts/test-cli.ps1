# Exercise the real Windows installer using a disposable home, a local binary
# and fixtures at the network and GitHub verification boundaries.
$ErrorActionPreference = 'Stop'
$root = Join-Path $env:RUNNER_TEMP 'install exercise'
New-Item -Path $root -ItemType Directory | Out-Null
$script = (Get-Content -Raw internal/cliinstall/install.ps1).Replace('$HOME', '$root')
$install = [ScriptBlock]::Create($script)
$binary = Join-Path $root downbad-windows-amd64.exe
go build -o $binary ./cmd/downbad
if ($LASTEXITCODE) { throw 'build failed' }
function Invoke-WebRequest($Uri,$OutFile,$TimeoutSec) {
  Copy-Item -LiteralPath (Join-Path $root ($Uri.Split('/')[-1])) -Destination $OutFile
}
function gh {
  if ($args -notcontains '--source-ref' -or $args -notcontains '--signer-workflow') { throw 'missing verification policy' }
  $global:LASTEXITCODE = $reject
}
function Expect-Failure {
  try { & $install } catch { return }
  throw 'bad download accepted'
}
$manifest = Join-Path $root SHA256SUMS
Set-Content -Path (Join-Path $root provenance.jsonl) -Value fixture
$hash = (Get-FileHash $binary).Hash
$reject = 0
Set-Content -Path $manifest -Value "# downbad-cli @VERSION@`nwrong  downbad-windows-amd64.exe"
Expect-Failure
Set-Content -Path $manifest -Value "# downbad-cli @VERSION@`n$hash  downbad-windows-amd64.exe"
$reject = 1
Expect-Failure
$dest = Join-Path $root '.local/bin/downbad.exe'
if (Test-Path $dest) {throw 'unexpected install'}
Set-Content -Path $dest -Value 'prior'
$reject = 0
& $install
& $install
if ((Get-FileHash $dest).Hash -ne $hash -or (Get-Content "$dest.previous") -ne 'prior') {throw 'lost rollback'}
