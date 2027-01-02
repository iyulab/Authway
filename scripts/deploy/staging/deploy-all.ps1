# Thin wrapper — staging target. 실제 로직: ../_shared/lib/deploy-all.core.ps1
param(
    [string]$ImageTag = "",
    [switch]$SkipHealthCheck,
    [string[]]$Services = @("auth-ui", "admin", "api")
)
& (Join-Path $PSScriptRoot "..\_shared\lib\deploy-all.core.ps1") `
    -Target "staging" `
    -ImageTag $ImageTag `
    -SkipHealthCheck:$SkipHealthCheck `
    -Services $Services
exit $LASTEXITCODE
