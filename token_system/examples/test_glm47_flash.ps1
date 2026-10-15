# Call glm-4.7-flash via platform gateway (OpenAI-compatible).
# POST {Gateway}/v1/chat/completions
# Authorization: Bearer sk-...
#
# Usage:
#   .\token_system\examples\test_glm47_flash.ps1
#   .\test_glm47_flash.ps1 -Prompt "hello"
#   .\test_glm47_flash.ps1 -Stream

param(
    [string]$Gateway = "http://127.0.0.1:8080",
    [string]$ApiKey = "sk-19f475c18182ea5908026c913a294c0250c074301a184398",
    [string]$Model = "glm-4.7-flash",
    [string]$Prompt = "你好，你是谁？",
    [switch]$Stream,
    [int]$TimeoutSec = 120
)

$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"

if (-not $ApiKey) {
    Write-Error "Missing API Key. Edit ApiKey default in this script."
    exit 2
}

$url = ($Gateway.TrimEnd("/") + "/v1/chat/completions")

$bodyObj = [ordered]@{
    model       = $Model
    messages    = @(@{ role = "user"; content = $Prompt })
    temperature = 1.0
    thinking    = @{ type = "enabled" }
}
if ($Stream) { $bodyObj["stream"] = $true }

$json = $bodyObj | ConvertTo-Json -Depth 6 -Compress
Write-Host "POST $url"
Write-Host "model: $Model"

$headers = @{
    "Authorization" = "Bearer $ApiKey"
    "Content-Type"  = "application/json"
}

if (-not $Stream) {
    try {
        $resp = Invoke-WebRequest -Uri $url -Method POST -Headers $headers -Body ([System.Text.Encoding]::UTF8.GetBytes($json)) -TimeoutSec $TimeoutSec
        Write-Host "status:" $resp.StatusCode
        $resp.Content
    } catch {
        if ($_.Exception.Response) {
            $code = [int]$_.Exception.Response.StatusCode
            $reader = [System.IO.StreamReader]::new($_.Exception.Response.GetResponseStream())
            $text = $reader.ReadToEnd()
            Write-Host "status:" $code
            Write-Host $text
        } else {
            Write-Host "request failed:" $_.Exception.Message
            Write-Host "Is the gateway listening on $Gateway ?"
        }
        exit 1
    }
    exit 0
}

$tmp = Join-Path $env:TEMP ("glm47_" + [guid]::NewGuid().ToString("n") + ".json")
$utf8NoBom = New-Object System.Text.UTF8Encoding $false
[System.IO.File]::WriteAllText($tmp, $json, $utf8NoBom)
$curlArgs = @(
    "-sS", "-N", "--max-time", "$TimeoutSec",
    "-H", "Content-Type: application/json",
    "-H", "Authorization: Bearer $ApiKey",
    "-d", "@$tmp",
    $url
)
try {
    & curl.exe @curlArgs
} finally {
    Remove-Item -Force $tmp -ErrorAction SilentlyContinue
}
