param(
  [Parameter(Mandatory=$true)][string]$BinDir,
  [Parameter(Mandatory=$true)][string]$OutDir,
  [Parameter(Mandatory=$true)][string]$Version
)
$ErrorActionPreference = 'Stop'

function Find-WixBin {
  $cmd = Get-Command candle.exe -ErrorAction SilentlyContinue
  if ($cmd) { return (Split-Path -Parent $cmd.Source) }
  $roots = @(
    (Join-Path ${env:ProgramFiles(x86)} 'WiX Toolset v3.14\bin'),
    (Join-Path ${env:ProgramFiles(x86)} 'WiX Toolset v3.11\bin'),
    (Join-Path $env:ProgramFiles 'WiX Toolset v3.14\bin')
  )
  foreach ($root in $roots) {
    if ($root -and (Test-Path (Join-Path $root 'candle.exe'))) { return $root }
  }
  $base = ${env:ProgramFiles(x86)}
  if ($base) {
    $found = Get-ChildItem -Path $base -Filter 'WiX Toolset*' -Directory -ErrorAction SilentlyContinue |
      Sort-Object Name -Descending |
      ForEach-Object { Join-Path $_.FullName 'bin' } |
      Where-Object { Test-Path (Join-Path $_ 'candle.exe') } |
      Select-Object -First 1
    if ($found) { return $found }
  }
  throw 'WiX v3 candle.exe not found'
}

$wixBin = Find-WixBin
Write-Host "WiX bin: $wixBin"
$candle = Join-Path $wixBin 'candle.exe'
if (-not (Test-Path $candle)) { throw "candle.exe not found at $candle" }
$light = Join-Path $wixBin 'light.exe'
$binAbs = (Resolve-Path $BinDir).Path
$outAbs = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutDir)
New-Item -ItemType Directory -Force -Path $outAbs | Out-Null
$work = Join-Path $outAbs 'wixobj'
Remove-Item -Recurse -Force $work -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force -Path $work | Out-Null

$rev = 0
if ($Version -match '^v?(\d+)\.(\d+)\.(\d+)(?:-[^-]+)?-(\d+)-g[0-9a-f]+') {
  $productVersion = "$($Matches[1]).$($Matches[2]).$($Matches[3]).$($Matches[4])"
} elseif ($Version -match '^v?(\d+)\.(\d+)\.(\d+)') {
  $productVersion = "$($Matches[1]).$($Matches[2]).$($Matches[3]).0"
} else {
  $productVersion = '0.0.0.0'
}
$displayVersion = $Version
$safeVersion = ($Version -replace '[^0-9A-Za-z._+-]', '_')
$wxsTemplate = Join-Path $PSScriptRoot 'steno.wxs'
$wxs = Join-Path $work 'steno.wxs'
$icon = Join-Path $PSScriptRoot 'steno.ico'
$license = Join-Path $PSScriptRoot 'license.rtf'
$binFiles = Get-ChildItem -Path $binAbs -File | Sort-Object Name
if (-not $binFiles) { throw "no files found in BinDir $binAbs" }
$fileXml = ($binFiles | ForEach-Object {
  $id = 'File_' + ($_.Name -replace '[^0-9A-Za-z_]', '_')
  '        <File Id="{0}" Source="{1}" />' -f $id, [System.Security.SecurityElement]::Escape($_.FullName)
}) -join "`r`n"
$wxsText = Get-Content -Raw -Path $wxsTemplate
if (-not $wxsText.Contains('<!--BIN_FILES-->')) { throw 'steno.wxs missing <!--BIN_FILES--> marker' }
$wxsText = $wxsText.Replace('<!--BIN_FILES-->', $fileXml)
[System.IO.File]::WriteAllText($wxs, $wxsText, [System.Text.UTF8Encoding]::new($false))
$wixobj = Join-Path $work 'steno.wixobj'
$msi = Join-Path $outAbs "steno-$safeVersion-x64.msi"

& $candle -arch x64 `
  "-dBinDir=$binAbs" `
  "-dProductVersion=$productVersion" `
  "-dDisplayVersion=$displayVersion" `
  "-dIconPath=$icon" `
  "-dLicensePath=$license" `
  -out $wixobj $wxs
if ($LASTEXITCODE -ne 0) { throw "candle failed with exit code $LASTEXITCODE" }

& $light -ext WixUIExtension -cultures:en-us -out $msi $wixobj
if ($LASTEXITCODE -ne 0) { throw "light failed with exit code $LASTEXITCODE" }

$zip = Join-Path $outAbs "steno-$safeVersion-windows-x64.zip"
Compress-Archive -Path (Join-Path $binAbs '*') -DestinationPath $zip -Force
Write-Host "Built $msi"
Write-Host "Built $zip"
Get-Item $msi, $zip | Select-Object FullName, Length
