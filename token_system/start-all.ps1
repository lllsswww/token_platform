# Start all token_system local services (compose + backends + web)
# Usage from repo root:  .\token_system\start-all.ps1
# From token_system:     .\start-all.ps1
#                        .\start-all.ps1 -Force   stop listeners then restart

param(
  [switch]$Force
)

$ErrorActionPreference = 'Stop'
$Root = $PSScriptRoot
$Web = Join-Path $Root 'web'

function Test-PortListen([int]$Port) {
  $null -ne (Get-NetTCPConnection -LocalPort $Port -State Listen -ErrorAction SilentlyContinue | Select-Object -First 1)
}

function Stop-PortListeners([int]$Port) {
  $pids = @(Get-NetTCPConnection -LocalPort $Port -State Listen -ErrorAction SilentlyContinue |
    Select-Object -ExpandProperty OwningProcess -Unique |
    Where-Object { $_ -gt 0 })
  foreach ($procId in $pids) {
    $name = (Get-Process -Id $procId -ErrorAction SilentlyContinue).ProcessName
    # Published compose ports belong to Docker. Killing that process takes MySQL and Redis down too.
    if ($name -match 'docker|wslrelay|wslhost') { continue }
    Stop-Process -Id $procId -Force -ErrorAction SilentlyContinue
  }
}

function Test-SmartAppControlEnforced {
  try {
    $v = (Get-ItemProperty -Path 'HKLM:\SYSTEM\CurrentControlSet\Control\CI\Policy' -Name 'VerifiedAndReputablePolicyState' -ErrorAction Stop).VerifiedAndReputablePolicyState
    return [int]$v -eq 1
  } catch {
    return $false
  }
}

function Start-GoServicesInDocker {
  param(
    [string]$Root,
    [string]$Bin,
    [array]$Services,
    [switch]$Force
  )

  $allUp = $true
  foreach ($s in $Services) {
    if (-not (Test-PortListen $s.Port)) { $allUp = $false }
  }
  if (-not $Force -and $allUp) {
    Write-Host '[skip] go services already listening'
    return
  }

  docker rm -f token-gw-apps 2>$null | Out-Null
  foreach ($s in $Services) {
    if (Test-PortListen $s.Port) { Stop-PortListeners $s.Port }
  }

  $linuxBin = Join-Path $Bin 'linux'
  New-Item -ItemType Directory -Force -Path $linuxBin | Out-Null
  $oldGOOS = $env:GOOS
  $oldGOARCH = $env:GOARCH
  $oldCGO = $env:CGO_ENABLED
  $env:GOOS = 'linux'
  $env:GOARCH = 'amd64'
  $env:CGO_ENABLED = '0'
  Push-Location $Root
  try {
    foreach ($s in $Services) {
      $out = Join-Path $linuxBin $s.Name
      & go build -o $out "./cmd/$($s.Name)"
      if ($LASTEXITCODE -ne 0) { throw "go build $($s.Name) (linux) failed (exit $LASTEXITCODE)" }
      Write-Host ("[build] {0}" -f $s.Name)
    }
  } finally {
    Pop-Location
    if ($null -eq $oldGOOS) { Remove-Item Env:GOOS -ErrorAction SilentlyContinue } else { $env:GOOS = $oldGOOS }
    if ($null -eq $oldGOARCH) { Remove-Item Env:GOARCH -ErrorAction SilentlyContinue } else { $env:GOARCH = $oldGOARCH }
    if ($null -eq $oldCGO) { Remove-Item Env:CGO_ENABLED -ErrorAction SilentlyContinue } else { $env:CGO_ENABLED = $oldCGO }
  }

  $runnerLines = @(
    '#!/bin/sh',
    'cd /src',
    'mkdir -p /src/bin',
    'chmod +x /src/bin/linux/*',
    'wait_port() {',
    '  i=0',
    '  while [ "$i" -lt 150 ]; do',
    '    if nc -z -w 1 127.0.0.1 "$1" 2>/dev/null; then return 0; fi',
    '    i=$((i+1))',
    '    sleep 0.2',
    '  done',
    '  echo "timeout waiting for port $1" >> /src/bin/startup.err.log',
    '  return 1',
    '}'
  )
  foreach ($s in $Services) {
    $runnerLines += "/src/bin/linux/$($s.Name) >> /src/bin/$($s.Name).err.log 2>&1 &"
    $runnerLines += "wait_port $($s.Port) || true"
  }
  $runnerLines += 'while true; do sleep 3600; done'
  $utf8 = New-Object System.Text.UTF8Encoding $false
  [System.IO.File]::WriteAllText((Join-Path $linuxBin 'run-all.sh'), (($runnerLines -join "`n") + "`n"), $utf8)

  $envSource = Join-Path $Root 'configs\local.env'
  if (-not (Test-Path $envSource)) { throw "missing $envSource" }
  $drop = @{
    CP_HTTP_ADDR = $true; GW_HTTP_ADDR = $true; METERING_HTTP_ADDR = $true
    BILLING_HTTP_ADDR = $true; COMPUTE_HTTP_ADDR = $true; INFERENCE_HTTP_ADDR = $true
    AI_HTTP_ADDR = $true; FAKE_UPSTREAM_ADDR = $true; TZ = $true
  }
  $kept = New-Object System.Collections.Generic.List[string]
  foreach ($line in [System.IO.File]::ReadAllLines($envSource)) {
    $trim = $line.Trim()
    if ($trim -match '^([A-Za-z0-9_]+)=') {
      if ($drop.ContainsKey($Matches[1])) { continue }
    }
    $line = $line.Replace('127.0.0.1:3307', 'token-gw-mysql:3306')
    $line = $line.Replace('127.0.0.1:6379', 'token-gw-redis:6379')
    $line = $line.Replace('127.0.0.1:9092', 'kafka:19092')
    $kept.Add($line)
  }
  foreach ($s in $Services) {
    $kept.Add("$($s.EnvKey)=0.0.0.0:$($s.Port)")
  }
  $kept.Add('TZ=Asia/Shanghai')
  $envFile = Join-Path $Bin 'docker.env'
  [System.IO.File]::WriteAllText($envFile, (($kept -join "`n") + "`n"), $utf8)

  $runtimeDir = Join-Path $Bin 'runtime'
  New-Item -ItemType Directory -Force -Path $runtimeDir | Out-Null
  $dockerfile = @"
FROM docker.m.daocloud.io/library/alpine:3.20
RUN sed -i 's#dl-cdn.alpinelinux.org#mirrors.aliyun.com#g' /etc/apk/repositories \
 && apk add --no-cache tzdata ca-certificates
ENV TZ=Asia/Shanghai
"@
  [System.IO.File]::WriteAllText((Join-Path $runtimeDir 'Dockerfile'), ($dockerfile.Trim() + "`n"), $utf8)
  docker build -t token-gw-runtime:local $runtimeDir
  if ($LASTEXITCODE -ne 0) { throw "docker build token-gw-runtime failed (exit $LASTEXITCODE)" }

  $publish = @()
  foreach ($s in $Services) { $publish += '-p'; $publish += "$($s.Port):$($s.Port)" }
  & docker run -d --name token-gw-apps --network token_system_default -w /src -v "${Root}:/src" --env-file $envFile @publish token-gw-runtime:local /bin/sh /src/bin/linux/run-all.sh
  if ($LASTEXITCODE -ne 0) { throw "docker run token-gw-apps failed (exit $LASTEXITCODE)" }

  $deadline = (Get-Date).AddMinutes(2)
  while ((Get-Date) -lt $deadline) {
    $ready = $true
    foreach ($s in $Services) {
      if (-not (Test-PortListen $s.Port)) { $ready = $false }
    }
    if ($ready) { break }
    $state = docker inspect -f '{{.State.Status}}' token-gw-apps 2>$null
    if ($state -and $state.Trim() -ne 'running') {
      docker logs token-gw-apps
      throw "token-gw-apps exited ($state). See bin\*.err.log"
    }
    Start-Sleep -Seconds 2
  }
  foreach ($s in $Services) {
    if (Test-PortListen $s.Port) {
      Write-Host ("[start] {0} :{1}" -f $s.Name, $s.Port)
    } else {
      Write-Host ("[down] {0} :{1}  (see bin\{0}.err.log)" -f $s.Name, $s.Port)
    }
  }
}

Write-Host '==> docker compose (mysql:3307 redis:6379 kafka:9092)'
Push-Location $Root
try {
  docker compose up -d
  if ($LASTEXITCODE -ne 0) { throw "docker compose up failed (exit $LASTEXITCODE)" }
} finally {
  Pop-Location
}

Write-Host '==> wait for MySQL :3307 and Redis :6379'
$deadline = (Get-Date).AddMinutes(2)
while (-not ((Test-PortListen 3307) -and (Test-PortListen 6379))) {
  if ((Get-Date) -gt $deadline) { throw 'MySQL/Redis not ready within 2 minutes' }
  Start-Sleep -Seconds 2
}
Start-Sleep -Seconds 3
Write-Host '[ok] MySQL + Redis listening'

Write-Host '==> wait for Kafka :9092'
$deadline = (Get-Date).AddMinutes(3)
while (-not (Test-PortListen 9092)) {
  if ((Get-Date) -gt $deadline) { throw 'Kafka not ready within 3 minutes' }
  Start-Sleep -Seconds 2
}
Write-Host '[ok] Kafka listening'

$envMap = @{}
$envFilePath = Join-Path $Root 'configs\local.env'
if (Test-Path $envFilePath) {
  foreach ($line in [System.IO.File]::ReadAllLines($envFilePath)) {
    $trim = $line.Trim()
    if ($trim -eq '' -or $trim.StartsWith('#')) { continue }
    if ($trim -match '^([A-Za-z0-9_]+)=(.*)$') {
      $envMap[$Matches[1]] = $Matches[2].Trim()
    }
  }
}
function Get-ListenPort([string]$Key, [int]$Fallback) {
  $addr = $script:envMap[$Key]
  if ($addr -match ':(\d+)\s*$') { return [int]$Matches[1] }
  return $Fallback
}
$services = @(
  @{ Name = 'controlplane'; EnvKey = 'CP_HTTP_ADDR';       Port = (Get-ListenPort 'CP_HTTP_ADDR' 8081) },
  @{ Name = 'gateway';      EnvKey = 'GW_HTTP_ADDR';       Port = (Get-ListenPort 'GW_HTTP_ADDR' 8080) },
  @{ Name = 'billing';      EnvKey = 'BILLING_HTTP_ADDR';  Port = (Get-ListenPort 'BILLING_HTTP_ADDR' 8083) },
  @{ Name = 'metering';     EnvKey = 'METERING_HTTP_ADDR'; Port = (Get-ListenPort 'METERING_HTTP_ADDR' 8082) },
  @{ Name = 'fakeupstream'; EnvKey = 'FAKE_UPSTREAM_ADDR'; Port = (Get-ListenPort 'FAKE_UPSTREAM_ADDR' 18080) },
  @{ Name = 'compute';      EnvKey = 'COMPUTE_HTTP_ADDR';  Port = (Get-ListenPort 'COMPUTE_HTTP_ADDR' 8084) },
  @{ Name = 'inference';    EnvKey = 'INFERENCE_HTTP_ADDR'; Port = (Get-ListenPort 'INFERENCE_HTTP_ADDR' 18090) },
  @{ Name = 'aiplatform';   EnvKey = 'AI_HTTP_ADDR';       Port = (Get-ListenPort 'AI_HTTP_ADDR' 8085) }
)

# go run drops the binary in the user go-build cache, which Application Control blocks.
# A normal build into bin\ is also blocked while Smart App Control is enforced: the exe is unsigned.
# In that case the services run as Linux binaries inside one container on the compose network.
$bin = Join-Path $Root 'bin'
New-Item -ItemType Directory -Force -Path $bin | Out-Null

Write-Host '==> go services'
if (Test-SmartAppControlEnforced) {
  Write-Host 'Smart App Control is on, so Windows will not start unsigned programs in bin\.'
  Write-Host 'Building Linux binaries and running them in Docker (network token_system_default).'
  Start-GoServicesInDocker -Root $Root -Bin $bin -Services $services -Force:$Force
} else {
  Push-Location $Root
  try {
    foreach ($s in $services) {
      if ($Force -and (Test-PortListen $s.Port)) {
        Stop-PortListeners $s.Port
        Start-Sleep -Milliseconds 400
        Write-Host ("[stop] {0} :{1}" -f $s.Name, $s.Port)
      }
      if (Test-PortListen $s.Port) {
        Write-Host ("[skip] {0} :{1} already listening" -f $s.Name, $s.Port)
        continue
      }
      $exe = Join-Path $bin "$($s.Name).exe"
      & go build -o $exe "./cmd/$($s.Name)"
      if ($LASTEXITCODE -ne 0) { throw "go build $($s.Name) failed (exit $LASTEXITCODE)" }
      $errLog = Join-Path $bin "$($s.Name).err.log"
      try {
        Start-Process -FilePath $exe -WorkingDirectory $Root -WindowStyle Hidden -RedirectStandardError $errLog
      } catch {
        throw @"
Windows blocked $exe (应用程序控制策略已阻止此文件).
Smart App Control is enforced and this program is unsigned. Re-run this script; it starts the services in Docker when that policy is on.
"@
      }
      Write-Host ("[start] {0} :{1}" -f $s.Name, $s.Port)
    }
  } finally {
    Pop-Location
  }
}

Write-Host '==> web :5173'
if (Test-PortListen 5173) {
  Write-Host '[skip] web :5173 already listening'
} else {
  Start-Process npm.cmd -ArgumentList 'run dev' -WorkingDirectory $Web -WindowStyle Hidden
  Write-Host '[start] web :5173'
}

Write-Host ''
Write-Host 'Console: http://127.0.0.1:5173/login  (admin / admin123)'
Write-Host 'Portal:  http://127.0.0.1:5173/portal/login'
Write-Host 'First go run may take tens of seconds. Port check:'
foreach ($p in (@($services | ForEach-Object { $_.Port }) + 5173)) {
  $c = Get-NetTCPConnection -LocalPort $p -State Listen -ErrorAction SilentlyContinue | Select-Object -First 1
  if ($c) { Write-Host ("OK   {0}" -f $p) } else { Write-Host ("DOWN {0}" -f $p) }
}