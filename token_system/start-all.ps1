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
    Stop-Process -Id $procId -Force -ErrorAction SilentlyContinue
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

$services = @(
  @{ Name = 'controlplane'; Port = 8081 },
  @{ Name = 'gateway';      Port = 8080 },
  @{ Name = 'billing';      Port = 8083 },
  @{ Name = 'metering';     Port = 8082 },
  @{ Name = 'fakeupstream'; Port = 18080 },
  @{ Name = 'compute';      Port = 8084 },
  @{ Name = 'inference';    Port = 18090 },
  @{ Name = 'aiplatform';   Port = 8085 }
)

# go run drops the binary in the user go-build cache, which Application Control blocks.
# Build into bin/ (gitignored) and start that exe instead.
$bin = Join-Path $Root 'bin'
New-Item -ItemType Directory -Force -Path $bin | Out-Null

Write-Host '==> go services'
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
    Start-Process -FilePath $exe -WorkingDirectory $Root -WindowStyle Hidden -RedirectStandardError $errLog
    Write-Host ("[start] {0} :{1}" -f $s.Name, $s.Port)
  }
} finally {
  Pop-Location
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
foreach ($p in 8081, 8080, 8082, 8083, 8084, 8085, 18080, 18090, 5173) {
  $c = Get-NetTCPConnection -LocalPort $p -State Listen -ErrorAction SilentlyContinue | Select-Object -First 1
  if ($c) { Write-Host ("OK   {0}" -f $p) } else { Write-Host ("DOWN {0}" -f $p) }
}