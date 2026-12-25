function Install-DownBad {
  $ErrorActionPreference = 'Stop'
  if (!$IsWindows -or $PSVersionTable.PSVersion -lt [version]'7.4') { throw 'Use Windows PowerShell Core 7.4+' }
  $version = '@VERSION@'
  $repo = 'shady-labs/downbad-infra'
  $base = "https://github.com/$repo/releases/download/cli-$version"
  $cpu = switch ([Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()) {
    'X64' {'amd64'}
    'Arm64' {'arm64'}
    default {throw 'Unsupported CPU'}
  }
  $name = "downbad-windows-$cpu.exe"
  $dir = Join-Path $HOME '.local/bin'
  [IO.Directory]::CreateDirectory($dir) | Out-Null
  $tmp = Join-Path $dir ([guid]::NewGuid().ToString())
  New-Item -Type Directory -Path $tmp | Out-Null
  try {
    foreach ($file in @('SHA256SUMS','provenance.jsonl',$name)) {
      Invoke-WebRequest "$base/$file" -OutFile (Join-Path $tmp $file) -TimeoutSec 120
    }
    $manifest = Join-Path $tmp SHA256SUMS
    $bundle = Join-Path $tmp provenance.jsonl
    gh attestation verify $manifest --bundle $bundle --repo $repo --signer-workflow "$repo/.github/workflows/cli-release.yml" --source-ref refs/heads/master --deny-self-hosted-runners
    if ($LASTEXITCODE -ne 0) {throw 'Invalid provenance'}
    $lines = Get-Content -LiteralPath $manifest
    if ($lines[0] -cne "# downbad-cli $version") {throw 'Wrong version'}
    $src = Join-Path $tmp $name
    $digest = (Get-FileHash -LiteralPath $src -Algorithm SHA256).Hash
    if ($lines -notcontains "$digest  $name") {throw 'Checksum mismatch'}
    & $src version
    if ($LASTEXITCODE -ne 0) {throw 'CLI failed its startup check'}
    $dest = Join-Path $dir 'downbad.exe'
    $backup = "$dest.previous"
    foreach ($file in @($dest,$backup)) {
      if ((Get-Item -LiteralPath $file -Force -ErrorAction SilentlyContinue).LinkType) {throw 'Refusing link'}
    }
    if ([IO.File]::Exists($dest)) {
      if ((Get-FileHash -LiteralPath $dest).Hash -eq $digest) {return}
      [IO.File]::Replace($src,$dest,$backup)
    } else { [IO.File]::Move($src,$dest) }
    Write-Output "Installed $dest. Add $dir to PATH and run downbad login."
  } finally { Remove-Item -LiteralPath $tmp -Recurse -Force }
}
Install-DownBad
